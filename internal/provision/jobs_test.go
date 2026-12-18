package provision

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"ahasva/internal/auth"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/google/uuid"
)

type roundtrip func(*http.Request) (*http.Response, error)

func (f roundtrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(code int, body any, location string) *http.Response {
	b, _ := json.Marshal(body)
	return &http.Response{StatusCode: code, Header: http.Header{"Location": []string{location}}, Body: io.NopCloser(strings.NewReader(string(b)))}
}
func TestStartAndAccessBoundaries(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	p := Profile{ID: "0123456789abcdef0123", Sub: Subscription{ID: uuid.NewString()}, Subject: "user", Region: "westeurope", Image: "digest", Client: uuid.NewString(), Timeout: 21600, Cron: "0 2 * * 0", CPUs: 0.5}
	a := Azure{ctx: context.Background(), Sub: p.Sub, tokens: map[string]azcore.AccessToken{"https://management.azure.com/": {Token: "test", ExpiresOn: time.Now().Add(time.Hour)}}}
	posts := 0
	var template object
	execName := p.Job() + "-run"
	http.DefaultTransport = roundtrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "management.azure.com" || req.Header.Get("Authorization") != "Bearer test" {
			t.Fatal("unexpected authorization destination")
		}
		switch req.URL.Path {
		case p.jobID():
			if req.Method == "GET" {
				return response(200, p.job(auth.Credentials{}), ""), nil
			}
		case p.jobID() + "/executions":
			var rows []object
			if template != nil {
				rows = []object{{"name": execName, "id": p.jobID() + "/executions/" + execName, "properties": object{"status": "Running", "template": template}}}
			}
			return response(200, object{"value": rows}, ""), nil
		case p.jobID() + "/start":
			if req.Method != "POST" {
				t.Fatal("wrong start method")
			}
			posts++
			if json.NewDecoder(req.Body).Decode(&template) != nil {
				t.Fatal("invalid override")
			}
			b, _ := json.Marshal(template)
			if strings.Contains(string(b), "Refresh") || !strings.Contains(string(b), "secretRef") || !strings.Contains(string(b), "full") {
				t.Fatal("unsafe or incomplete override")
			}
			return response(202, nil, "https://management.azure.com"+a.base()+"/operation"), nil
		case a.base() + "/operation":
			if req.Method != "GET" {
				t.Fatal("start repeated")
			}
			return response(200, object{"name": execName}, ""), nil
		}
		t.Fatal("unexpected request")
		return nil, nil
	})
	x, e := a.Start(p, "full")
	if e != nil || x.Name != execName || x.State != "Running" || uuid.Validate(x.Run) != nil {
		t.Fatal(x, e)
	}
	if _, e = a.Start(p, "backup"); e == nil || posts != 1 {
		t.Fatal("overlap")
	}
	http.DefaultTransport = roundtrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "management.azure.com" {
			t.Fatal("credential forwarding")
		}
		if strings.HasSuffix(req.URL.Path, "/start") {
			return response(202, nil, "https://invalid.example/operation"), nil
		}
		return response(403, object{"error": object{"code": "AuthorizationFailed", "message": "sensitive content"}}, ""), nil
	})
	if _, e = a.arm("POST", p.jobID()+"/start", appAPI, nil); e == nil {
		t.Fatal("cross-origin response")
	}
	if _, e = a.get(p.jobID(), appAPI); e == nil || strings.Contains(e.Error(), "sensitive") || !strings.Contains(e.Error(), "AuthorizationFailed") {
		t.Fatal("unsafe error", e)
	}
}
func TestProtectionDrift(t *testing.T) {
	b, _ := json.Marshal(protection())
	var v object
	json.Unmarshal(b, &v)
	if !protected(v) {
		t.Fatal(v)
	}
	obj(v["deleteRetentionPolicy"])["days"] = float64(7)
	if protected(v) {
		t.Fatal("short retention accepted")
	}
}
