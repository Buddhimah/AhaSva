package provision

import (
	"ahasva/internal/auth"
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestAzureCLIInstallation(t *testing.T) {
	if _, err := exec.LookPath("az"); err != nil || os.Getenv("AHASVA_TEST_AZ") != "1" {
		t.Skip("opt in to Azure version check")
	}
	a, e := Open(context.Background(), t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if a.dir == "" {
		t.Fatal("shared config")
	}
}
func TestJobAndProfiles(t *testing.T) {
	dir := t.TempDir()
	p := Profile{Name: "alpha", ID: "1234567890abcdef1234", Region: "westeurope", Sub: Subscription{ID: uuid.NewString(), TenantID: uuid.NewString()}, Principal: uuid.NewString(), Client: uuid.NewString(), Session: uuid.NewString(), CPUs: 0.5, Timeout: 21600, Cron: "0 2 * * 0", Subject: "first", Image: "pinned"}
	if err := p.Save(dir); err != nil {
		t.Fatal(err)
	}
	c := auth.Credentials{Refresh: "only-in-secret"}
	b, _ := json.Marshal(p.job(c))
	var job object
	json.Unmarshal(b, &job)
	if !p.matchesJob(job) {
		t.Fatal("readback rejected")
	}
	delete(obj(props(job)["configuration"]), "secrets")
	b, _ = json.Marshal(job)
	if strings.Contains(string(b), c.Refresh) {
		t.Fatal("exposed credential")
	}
	p.Name = "beta"
	p.Subject = "second"
	p.ID = "1234567890abcdef1235"
	if p.matchesJob(job) {
		t.Fatal("wrong deployment accepted")
	}
	if e := p.Save(dir); e != nil {
		t.Fatal(e)
	}
	profiles, e := Profiles(dir)
	if e != nil || len(profiles) != 2 || profiles[0].Subject == profiles[1].Subject {
		t.Fatal(e)
	}
	p.Name = "../escape"
	if p.Save(dir) == nil {
		t.Fatal("path traversal")
	}
	if !matches([]any{"Microsoft.Storage/*"}, "Microsoft.Storage/storageAccounts/write") || matches([]any{"*/read"}, "Microsoft.Authorization/roleAssignments/write") {
		t.Fatal("permission check")
	}
}
