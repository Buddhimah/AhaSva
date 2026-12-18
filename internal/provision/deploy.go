package provision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"ahasva/internal/auth"
	"ahasva/internal/backup"
	"ahasva/internal/image"
	"ahasva/internal/vault"
	"github.com/google/uuid"
)

const (
	storageAPI  = "2023-05-01"
	appAPI      = "2025-01-01"
	acrAPI      = "2025-11-01"
	groupAPI    = "2022-09-01"
	identityAPI = "2023-01-31"
)

var ownership = errors.New("resource ownership, region or binding mismatch; refusing to modify it")

func (p Profile) resource(properties object) object {
	return object{"location": p.Region, "tags": p.tags(), "properties": properties}
}
func (a *Azure) ensure(p Profile, path, api string, body object) (object, error) {
	current, err := a.get(path, api)
	if err == nil && (!p.owns(current) || current["location"] != p.Region) {
		return nil, ownership
	}
	if errors.Is(err, absent) || err == nil && props(current)["provisioningState"] == "Failed" {
		if _, err = a.arm("PUT", path, api, body); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	return a.poll(path, api, p.owns)
}
func protection() object {
	keep := object{"enabled": true, "days": 90}
	return object{"isVersioningEnabled": true, "deleteRetentionPolicy": keep, "containerDeleteRetentionPolicy": keep}
}
func protected(v object) bool {
	for _, key := range []string{"deleteRetentionPolicy", "containerDeleteRetentionPolicy"} {
		k := obj(v[key])
		if k["enabled"] != true || k["days"] != float64(90) {
			return false
		}
	}
	return v["isVersioningEnabled"] == true
}
func secure(v object) bool {
	s := props(v)
	return v["kind"] == "StorageV2" && obj(v["sku"])["name"] == "Standard_LRS" && s["minimumTlsVersion"] == "TLS1_2" && s["supportsHttpsTrafficOnly"] == true && s["allowBlobPublicAccess"] == false && s["allowSharedKeyAccess"] == false && s["isHnsEnabled"] != true && s["accessTier"] == "Hot"
}
func (a *Azure) storage(p Profile) (string, error) {
	body := p.resource(object{"accessTier": "Hot", "minimumTlsVersion": "TLS1_2", "supportsHttpsTrafficOnly": true, "isHnsEnabled": false, "allowBlobPublicAccess": false, "allowSharedKeyAccess": false, "defaultToOAuthAuthentication": true})
	body["kind"] = "StorageV2"
	body["sku"] = object{"name": "Standard_LRS"}
	v, e := a.ensure(p, p.store(), storageAPI, body)
	if e != nil {
		return "", e
	}
	if !secure(v) {
		return "", errors.New("storage protection drift; inspect HTTPS, HNS, keys, anonymous access and SKU")
	}
	svc := p.store() + "/blobServices/default"
	if _, e = a.arm("PUT", svc, storageAPI, object{"properties": protection()}); e != nil {
		return "", e
	}
	if _, e = a.poll(svc, storageAPI, func(v object) bool { return protected(props(v)) }); e != nil {
		return "", e
	}
	path := svc + "/containers/backup"
	v, e = a.get(path, storageAPI)
	if errors.Is(e, absent) {
		if _, e = a.arm("PUT", path, storageAPI, object{"properties": object{"publicAccess": "None", "metadata": p.tags()}}); e != nil {
			return "", e
		}
		v, e = a.poll(path, storageAPI, func(v object) bool { return true })
	}
	if e != nil {
		return "", e
	}
	if props(v)["publicAccess"] != "None" || obj(props(v)["metadata"])["ahasva"] != p.ID {
		return "", ownership
	}
	// Probe anonymous container access without credentials or a network exception.
	client := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(a.ctx, "HEAD", "https://"+p.Account()+".blob.core.windows.net/backup?restype=container", nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", errors.New("cannot verify anonymous container access; check network and DNS")
	}
	resp.Body.Close()
	switch resp.StatusCode {
	case 401, 403, 404, 409:
		fmt.Printf("Anonymous container probe rejected (HTTP %d)\n", resp.StatusCode)
	default:
		return "", fmt.Errorf("anonymous access protection unconfirmed (HTTP %d)", resp.StatusCode)
	}
	return path, nil
}
func (a *Azure) publish(p *Profile, img *image.Image, principal string) error {
	body := p.resource(object{"roleAssignmentMode": "LegacyRegistryPermissions", "adminUserEnabled": false, "anonymousPullEnabled": false, "policies": object{"azureADAuthenticationAsArmPolicy": object{"status": "enabled"}}})
	body["sku"] = object{"name": "Basic"}
	reg, e := a.ensure(*p, p.registry(), acrAPI, body)
	if e != nil {
		return e
	}
	server := str(props(reg)["loginServer"])
	policy := obj(obj(props(reg)["policies"])["azureADAuthenticationAsArmPolicy"])
	if !strings.EqualFold(str(policy["status"]), "enabled") || props(reg)["roleAssignmentMode"] != "LegacyRegistryPermissions" {
		return errors.New("ACR must allow ARM audience tokens and registry RBAC for managed identity pulls")
	}
	if server != p.Registry()+".azurecr.io" || props(reg)["adminUserEnabled"] != false || props(reg)["anonymousPullEnabled"] == true {
		return errors.New("unexpected registry endpoint or authorization settings")
	}
	if e = a.assign(p.registry(), principal, "ServicePrincipal", pull); e != nil {
		return e
	}
	if e = a.assign(p.registry(), p.Principal, "User", push); e != nil {
		return e
	}
	target := server + "/ahasva/worker@" + img.Digest
	if p.Image != "" && p.Image != target {
		return errors.New("this profile pins another build; resume with the original CLI")
	}
	for n := 0; n < 24; n++ {
		var token struct{ AccessToken, LoginServer string }
		e = a.az(a.ctx, &token, "acr", "login", "--name", p.Registry(), "--expose-token", "--subscription", p.Sub.ID)
		if e == nil && token.LoginServer == server {
			ctx, stop := context.WithTimeout(a.ctx, 5*time.Minute)
			e = img.Push(ctx, server, token.AccessToken)
			stop()
			if e == nil {
				p.Image = target
				return nil
			}
		}
		if n == 0 {
			fmt.Println("Waiting for ACR access to propagate")
		}
		if err := a.wait(10 * time.Second); err != nil {
			return err
		}
	}
	return errors.New("ACR upload or digest check failed; check AcrPush, registry policy and network")
}
func (a *Azure) Deploy(p *Profile, img *image.Image, c auth.Credentials, dir string) error {
	if p.Recovery || c.Subject != p.Subject {
		return ownership
	}
	fmt.Println("Checking subscription, permission grants and providers")
	if e := a.preflight(*p); e != nil {
		return e
	}
	fmt.Println("Preparing dedicated resource group and protected Blob container")
	if _, e := a.ensure(*p, p.GroupID(), groupAPI, object{"location": p.Region, "tags": p.tags()}); e != nil {
		return e
	}
	scope, e := a.storage(*p)
	if e != nil {
		return e
	}
	fmt.Println("Binding managed identity and container-scoped roles")
	id, e := a.ensure(*p, p.identity(), identityAPI, object{"location": p.Region, "tags": p.tags()})
	if e != nil {
		return e
	}
	principal := str(props(id)["principalId"])
	client := str(props(id)["clientId"])
	if uuid.Validate(client) != nil || p.Client != "" && p.Client != client {
		return ownership
	}
	p.Client = client
	writer, e := a.role(*p)
	if e != nil {
		return e
	}
	if e = a.assign(scope, principal, "ServicePrincipal", writer); e != nil {
		return e
	}
	if e = a.assign(scope, p.Principal, "User", reader); e != nil {
		return e
	}
	fmt.Println("Publishing worker to private ACR and checking digest")
	if e = a.publish(p, img, principal); e != nil {
		return e
	}
	if e = p.Save(dir); e != nil {
		return e
	}
	fmt.Println("Creating consumption environment and scheduled job")
	if _, e = a.ensure(*p, p.env(), appAPI, p.resource(object{"appLogsConfiguration": object{"destination": "none"}})); e != nil {
		return e
	}
	v, e := vault.New(p.Account(), p.Subject, a)
	if e != nil {
		return e
	}
	for n := 0; ; n++ {
		idx, err := v.Index(a.ctx)
		if errors.Is(err, backup.Missing) {
			break
		}
		if err == nil {
			if idx.Last != "" {
				if _, err = v.Report(a.ctx, idx.Last); err != nil {
					return err
				}
			}
			break
		}
		if n >= 30 {
			return errors.New("Blob Reader access unavailable; check role propagation and networking")
		}
		if e = a.wait(10 * time.Second); e != nil {
			return e
		}
	}
	job, e := a.get(p.jobID(), appAPI)
	if e == nil && !p.owns(job) {
		return ownership
	}
	if e != nil && !errors.Is(e, absent) {
		return e
	}
	body := p.job(c)
	for i := 0; i < 20; i++ {
		_, e = a.arm("PUT", p.jobID(), appAPI, body)
		if e == nil {
			break
		}
		if !strings.Contains(e.Error(), "InvalidParameterValueInContainerTemplate") && !strings.Contains(e.Error(), "ContainerAppJobInvalidContainerRegistry") && !strings.Contains(e.Error(), "Unauthorized") {
			return e
		}
		if err := a.wait(10 * time.Second); err != nil {
			return err
		}
	}
	if e != nil {
		return e
	}
	_, e = a.poll(p.jobID(), appAPI, p.matchesJob)
	return e
}
func (p Profile) template(mode, run string) object {
	env := []object{{"name": "ACCOUNT", "value": p.Account()}, {"name": "AZURE_CLIENT_ID", "value": p.Client}, {"name": "SUBJECT", "value": p.Subject}, {"name": "GOOGLE_AUTH", "secretRef": "google-auth"}}
	if run != "" {
		env = append(env, object{"name": "MODE", "value": mode}, object{"name": "RUN_ID", "value": run})
	}
	return object{"containers": []object{{"name": "worker", "image": p.Image, "resources": object{"cpu": p.CPUs, "memory": fmt.Sprintf("%gGi", 2*p.CPUs)}, "env": env}}}
}
func (p Profile) schedule() object {
	return object{"cronExpression": p.Cron, "parallelism": 1, "replicaCompletionCount": 1}
}
func secret(c auth.Credentials) []object {
	b, _ := json.Marshal(c)
	return []object{{"name": "google-auth", "value": string(b)}}
}
func (p Profile) job(c auth.Credentials) object {
	config := object{"triggerType": "Schedule", "scheduleTriggerConfig": p.schedule(), "replicaTimeout": p.Timeout, "replicaRetryLimit": 0, "secrets": secret(c), "registries": []object{{"server": p.Registry() + ".azurecr.io", "identity": p.identity()}}}
	v := p.resource(object{"environmentId": p.env(), "configuration": config, "template": p.template("", "")})
	v["identity"] = object{"type": "UserAssigned", "userAssignedIdentities": object{p.identity(): object{}}}
	return v
}
func Cron(v object) string {
	return str(obj(obj(props(v)["configuration"])["scheduleTriggerConfig"])["cronExpression"])
}
func (p Profile) matchesJob(v object) bool {
	config := obj(props(v)["configuration"])
	schedule := obj(config["scheduleTriggerConfig"])
	bindings := obj(obj(v["identity"])["userAssignedIdentities"])
	containers := array(obj(props(v)["template"])["containers"])
	registries := array(config["registries"])
	if !p.owns(v) || !strings.EqualFold(str(props(v)["environmentId"]), p.env()) || len(bindings) != 1 || len(containers) != 1 || len(registries) != 1 || !strings.EqualFold(str(obj(registries[0])["identity"]), p.identity()) || obj(registries[0])["server"] != p.Registry()+".azurecr.io" {
		return false
	}
	for id := range bindings {
		if !strings.EqualFold(id, p.identity()) {
			return false
		}
	}
	c := obj(containers[0])
	env := object{}
	for _, x := range array(c["env"]) {
		k := str(obj(x)["name"])
		env[k] = obj(x)["value"]
		if k == "GOOGLE_AUTH" {
			env[k] = obj(x)["secretRef"]
		}
	}
	return env["ACCOUNT"] == p.Account() && env["SUBJECT"] == p.Subject && env["AZURE_CLIENT_ID"] == p.Client && env["GOOGLE_AUTH"] == "google-auth" && c["image"] == p.Image && Cron(v) == p.Cron && config["triggerType"] == "Schedule" && config["replicaTimeout"] == float64(p.Timeout) && schedule["parallelism"] == float64(1) && schedule["replicaCompletionCount"] == float64(1)
}
