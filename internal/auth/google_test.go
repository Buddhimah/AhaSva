package auth

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"
)

type mock struct {
	grant
	id string
}

func (m mock) exchange(_ context.Context, endpoint string, v url.Values) (grant, error) {
	if endpoint != tokenEndpoint || len(v.Get("code_verifier")) != 43 {
		return grant{}, denied
	}
	return m.grant, nil
}
func (m mock) about(context.Context, string) (string, error) { return m.id, nil }
func TestConsent(t *testing.T) {
	if _, e := Import(strings.NewReader("{}")); e == nil {
		t.Fatal()
	}
	d, e := Import(strings.NewReader(`{"installed":{"client_id":"demo.apps.googleusercontent.com","client_secret":"fixture","token_uri":"https://invalid.example"}}`))
	if e != nil {
		t.Fatal(e)
	}
	for _, mode := range []string{"state", "expiry", "redirect", "refresh", "scope", "empty", "about", "ok"} {
		r := "http://127.0.0.1:12345/"
		f, u, e := begin(d, r)
		if e != nil || strings.Contains(u, "fixture") || strings.Contains(u, "invalid.example") {
			t.Fatal()
		}
		q := url.Values{"state": {f.state}, "code": {"fixture"}}
		m := mock{grant{"a", "r", Scope, time.Now().Add(time.Hour)}, "subject"}
		switch mode {
		case "state":
			q.Set("state", "wrong")
		case "expiry":
			f.expires = time.Time{}
		case "redirect":
			r += "other"
		case "refresh":
			m.refresh = ""
		case "scope":
			m.scope += " write"
		case "empty":
			m.scope = ""
		case "about":
			m.id = ""
		}
		_, _, e = f.finish(context.Background(), m, r, q)
		if (e == nil) != (mode == "ok") {
			t.Fatal(mode)
		}
		if mode == "ok" {
			if _, _, e = f.finish(context.Background(), m, r, q); e == nil {
				t.Fatal()
			}
		}
	}
}
