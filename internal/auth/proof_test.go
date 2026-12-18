package auth

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) { return t(r) }
func TestLoopback(t *testing.T) {
	ctx := context.Background()
	d := Desktop{"demo.apps.googleusercontent.com", "fixture"}
	hits := 0
	g := googleHTTP{transport(func(r *http.Request) (*http.Response, error) {
		hits++
		var body string
		switch {
		case r.URL.String() == tokenEndpoint && r.Method == "POST":
			body = `{"access_token":"fake","refresh_token":"sample","expires_in":3600,"token_type":"Bearer","scope":"` + Scope + `"}`
		case r.URL.Host == "www.googleapis.com" && r.URL.Path == "/drive/v3/about" && r.Method == "GET" && r.Header.Get("Authorization") == "Bearer fake":
			body = `{"user":{"permissionId":"same"}}`
		default:
			t.Fatal("unexpected request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})}
	err := authorize(ctx, d, g, func(link string) error {
		u, _ := url.Parse(link)
		q := u.Query()
		if q.Get("scope") != Scope || q.Get("code_challenge_method") != "S256" {
			t.Fatal()
		}
		client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
		for _, state := range []string{"wrong", q.Get("state")} {
			res, err := client.Get(q.Get("redirect_uri") + "?code=sample&state=" + state)
			if err != nil {
				return err
			}
			res.Body.Close()
			if state == "wrong" && res.StatusCode != 400 {
				t.Fatal()
			}
		}
		return nil
	}, &Credentials{})
	if err != nil || hits != 2 {
		t.Fatal("proof failed")
	}
	old := grant{scope: Scope, refresh: "sample"}
	if _, err := g.refresh(ctx, d, old, "same"); err != nil {
		t.Fatal()
	}
	if _, err := g.refresh(ctx, d, old, "other"); err == nil {
		t.Fatal()
	}
	old.refresh = "rotated"
	if _, err := g.refresh(ctx, d, old, "same"); err == nil {
		t.Fatal()
	}
}
