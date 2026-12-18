package provision

import (
	"errors"
	"fmt"
	"github.com/google/uuid"
	"regexp"
	"strings"
	"time"
)

const authAPI = "2022-04-01"
const reader = "2a2b9908-6ea1-4ae2-8e65-a410df84e7d1"
const pull = "7f951dda-4ed3-4680-a7ca-43fe172d538d"
const push = "8311e382-0749-4cb8-b61a-304f252e45ec"

func stable(s string) string {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte(strings.ToLower(s))).String()
}
func matches(patterns []any, action string) bool {
	for _, v := range patterns {
		re := "(?i)^" + strings.ReplaceAll(regexp.QuoteMeta(str(v)), "\\*", ".*") + "$"
		if ok, _ := regexp.MatchString(re, action); ok {
			return true
		}
	}
	return false
}
func (a *Azure) preflight(p Profile) error {
	if p.Recovery || !p.Valid() || p.Sub.ID != a.Sub.ID || p.Sub.TenantID != a.Sub.TenantID || p.Principal != a.User {
		return LoginError
	}
	sub, e := a.get(a.base(), "2022-12-01")
	if e != nil {
		return e
	}
	if sub["state"] != "Enabled" || sub["tenantId"] != p.Sub.TenantID {
		return errors.New("check active subscription, tenant and billing")
	}
	rights, e := a.get(a.base()+"/providers/Microsoft.Authorization/permissions", "2022-04-01")
	if e != nil {
		return e
	}
	actions := []string{"Microsoft.Resources/subscriptions/resourceGroups/write", "Microsoft.Authorization/roleAssignments/write", "Microsoft.Authorization/roleDefinitions/write", "Microsoft.Storage/storageAccounts/write", "Microsoft.ManagedIdentity/userAssignedIdentities/write", "Microsoft.ManagedIdentity/userAssignedIdentities/assign/action", "Microsoft.App/managedEnvironments/write", "Microsoft.App/jobs/write", "Microsoft.App/jobs/start/action", "Microsoft.ContainerRegistry/registries/write"}
	for _, action := range actions {
		granted := false
		for _, v := range array(rights["value"]) {
			if matches(array(obj(v)["actions"]), action) && !matches(array(obj(v)["notActions"]), action) {
				granted = true
				break
			}
		}
		if !granted {
			return fmt.Errorf("no subscription permission reported for %s; ask your administrator to grant access", action)
		}
	}
	for _, ns := range providers {
		path := a.base() + "/providers/" + ns
		v, err := a.get(path, providersAPI)
		if err != nil {
			return err
		}
		if v["registrationState"] == "Registered" {
			continue
		}
		fmt.Println("Registering", ns)
		if _, err = a.arm("POST", path+"/register", providersAPI, nil); err != nil {
			return fmt.Errorf("requires %s/register/action: %w", ns, err)
		}
		if _, err = a.poll(path, providersAPI, func(v object) bool { return v["registrationState"] == "Registered" }); err != nil {
			return err
		}
	}
	return nil
}
func (a *Azure) role(p Profile) (string, error) {
	id := stable(p.GroupID() + "/writer")
	path := a.base() + "/providers/Microsoft.Authorization/roleDefinitions/" + id
	data := []string{"Microsoft.Storage/storageAccounts/blobServices/containers/blobs/read", "Microsoft.Storage/storageAccounts/blobServices/containers/blobs/write"}
	role := object{"properties": object{"roleName": "Ahasva writer " + p.ID, "description": "Read and write backup blobs without delete", "type": "CustomRole", "assignableScopes": []string{p.GroupID()}, "permissions": []object{{"actions": []string{}, "notActions": []string{}, "dataActions": data, "notDataActions": []string{}}}}}
	v, err := a.get(path, authAPI)
	if errors.Is(err, absent) {
		if _, err = a.arm("PUT", path, authAPI, role); err != nil {
			return "", err
		}
		v, err = a.poll(path, authAPI, func(object) bool { return true })
	}
	if err != nil {
		return "", err
	}
	r := props(v)
	perms := array(r["permissions"])
	scopes := array(r["assignableScopes"])
	invalid := errors.New("custom role already exists with unexpected permissions or scope")
	if r["roleName"] != "Ahasva writer "+p.ID || len(perms) != 1 || len(scopes) != 1 || !strings.EqualFold(str(scopes[0]), p.GroupID()) {
		return "", invalid
	}
	perm := obj(perms[0])
	grants := array(perm["dataActions"])
	if len(array(perm["actions"])) != 0 || len(grants) != 2 || !((grants[0] == data[0] && grants[1] == data[1]) || (grants[1] == data[0] && grants[0] == data[1])) {
		return "", invalid
	}
	return id, nil
}
func (a *Azure) assign(scope, principal, kind, role string) error {
	if uuid.Validate(principal) != nil {
		return errors.New("missing Azure principal ID")
	}
	path := scope + "/providers/Microsoft.Authorization/roleAssignments/" + stable(scope+principal+role)
	roleID := a.base() + "/providers/Microsoft.Authorization/roleDefinitions/" + role
	v, err := a.get(path, authAPI)
	if errors.Is(err, absent) {
		for n := 0; n < 24; n++ {
			_, err = a.arm("PUT", path, authAPI, object{"properties": object{"roleDefinitionId": roleID, "principalId": principal, "principalType": kind}})
			if err == nil {
				break
			}
			if !strings.Contains(err.Error(), "RoleDefinitionDoesNotExist") && !strings.Contains(err.Error(), "PrincipalNotFound") && !errors.Is(err, absent) {
				return err
			}
			if err = a.wait(5 * time.Second); err != nil {
				return err
			}
		}
		v, err = a.poll(path, authAPI, func(object) bool { return true })
	}
	if err != nil {
		return err
	}
	if !strings.EqualFold(str(props(v)["principalId"]), principal) || !strings.EqualFold(str(props(v)["roleDefinitionId"]), roleID) || !strings.EqualFold(str(props(v)["scope"]), scope) {
		return errors.New("unexpected role assignment binding")
	}
	return nil
}
