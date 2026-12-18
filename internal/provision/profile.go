package provision

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type Profile struct {
	Recovery                                                                  bool
	Name, ID, Email, Subject, Region, Cron, Image, Principal, Client, Session string
	Sub                                                                       Subscription
	Timeout                                                                   int
	CPUs                                                                      float64
}

func (p Profile) Account() string  { return "ah" + p.ID }
func (p Profile) Registry() string { return "acr" + p.ID }
func (p Profile) Group() string    { return "ahasva-" + p.ID }
func (p Profile) Job() string      { return "backup-" + p.ID }
func (p Profile) GroupID() string {
	return "/subscriptions/" + p.Sub.ID + "/resourceGroups/" + p.Group()
}
func (p Profile) rid(kind string) string { return p.GroupID() + "/providers/" + kind }
func (p Profile) jobID() string          { return p.rid("Microsoft.App/jobs/" + p.Job()) }
func (p Profile) identity() string {
	return p.rid("Microsoft.ManagedIdentity/userAssignedIdentities/worker")
}
func (p Profile) env() string { return p.rid("Microsoft.App/managedEnvironments/environment") }
func (p Profile) registry() string {
	return p.rid("Microsoft.ContainerRegistry/registries/" + p.Registry())
}
func (p Profile) store() string      { return p.rid("Microsoft.Storage/storageAccounts/" + p.Account()) }
func (p Profile) tags() object       { return object{"ahasva": p.ID} }
func (p Profile) owns(v object) bool { return obj(v["tags"])["ahasva"] == p.ID }

func (a *Azure) Recover(p *Profile, group string) error {
	if !regexp.MustCompile("^ahasva-[a-f0-9]{20}$").MatchString(group) {
		return errors.New("expected the original ahasva- resource group name")
	}
	p.ID = strings.TrimPrefix(group, "ahasva-")
	p.Sub = a.Sub
	store, e := a.get(p.store(), storageAPI)
	if e != nil {
		return e
	}
	if !p.owns(store) {
		return ownership
	}
	p.Region = str(store["location"])
	p.Recovery = true
	p.Email = "Azure-only recovery"
	return nil
}

var ValidName = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,39}$")
var region = regexp.MustCompile("^[a-z0-9]{2,40}$")

func (p Profile) Valid() bool {
	return ValidName.MatchString(p.Name) && filepath.IsLocal(p.Name+".json") && regexp.MustCompile("^[a-f0-9]{20}$").MatchString(p.ID) && uuid.Validate(p.Session) == nil && uuid.Validate(p.Sub.ID) == nil && uuid.Validate(p.Sub.TenantID) == nil && region.MatchString(p.Region) && p.Subject != "" && (p.Recovery || uuid.Validate(p.Principal) == nil && (p.CPUs == 0.5 || p.CPUs == 1 || p.CPUs == 2) && p.Timeout >= 300 && p.Timeout <= 86400)
}
func (p Profile) Save(dir string) error {
	if !p.Valid() {
		return errors.New("invalid profile")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, e := os.CreateTemp(dir, ".profile-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(p)
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(dir, p.Name+".json"))
}
func Profiles(dir string) ([]Profile, error) {
	files, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ps []Profile
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		b, e := os.ReadFile(filepath.Join(dir, f.Name()))
		var p Profile
		if e != nil || json.Unmarshal(b, &p) != nil || !p.Valid() || p.Name+".json" != f.Name() {
			return nil, fmt.Errorf("cannot validate profile %q", f.Name())
		}
		ps = append(ps, p)
	}
	return ps, nil
}

const providersAPI = "2021-04-01"

var providers = []string{"Microsoft.Storage", "Microsoft.ManagedIdentity", "Microsoft.App", "Microsoft.OperationalInsights", "Microsoft.ContainerRegistry"}

func (a *Azure) Regions() ([]string, error) {
	var locs []struct{ Name, DisplayName string }
	if e := a.az(a.ctx, &locs, "account", "list-locations", "--subscription", a.Sub.ID); e != nil {
		return nil, e
	}
	allowed := map[string]bool{}
	for provider, kind := range map[string]string{"Microsoft.App": "managedEnvironments", "Microsoft.Storage": "storageAccounts", "Microsoft.ContainerRegistry": "registries"} {
		v, e := a.get(a.base()+"/providers/"+provider, providersAPI)
		if e != nil {
			return nil, e
		}
		for _, t := range array(v["resourceTypes"]) {
			if strings.EqualFold(str(obj(t)["resourceType"]), kind) {
				for _, l := range array(obj(t)["locations"]) {
					allowed[provider+str(l)] = true
				}
			}
		}
	}
	var list []string
	for _, l := range locs {
		if region.MatchString(l.Name) && allowed["Microsoft.App"+l.DisplayName] && allowed["Microsoft.Storage"+l.DisplayName] && allowed["Microsoft.ContainerRegistry"+l.DisplayName] {
			list = append(list, l.Name)
		}
	}
	if len(list) == 0 {
		return nil, errors.New("no common Container Apps, Storage and ACR location reported for this subscription")
	}
	sort.Strings(list)
	return list, nil
}
