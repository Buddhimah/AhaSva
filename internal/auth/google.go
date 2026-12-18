package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const Scope = "https://www.googleapis.com/auth/drive.readonly"
const tokenEndpoint = "https://oauth2.googleapis.com/token"

var denied = errors.New("authorization could not be verified")

type Desktop struct{ id, secret string }

func Import(r io.Reader) (Desktop, error) {
	var cfg struct {
		Installed struct {
			ID     string `json:"client_id"`
			Secret string `json:"client_secret"`
		} `json:"installed"`
	}
	b, e := io.ReadAll(io.LimitReader(r, 65537))
	if e != nil || len(b) > 65536 || json.Unmarshal(b, &cfg) != nil {
		return Desktop{}, denied
	}
	d := Desktop{cfg.Installed.ID, cfg.Installed.Secret}
	if !regexp.MustCompile(`^[a-zA-Z0-9_-]+\.apps\.googleusercontent\.com$`).MatchString(d.id) || strings.TrimSpace(d.secret) == "" {
		return Desktop{}, denied
	}
	return d, nil
}

type flow struct {
	client                    Desktop
	state, verifier, redirect string
	expires                   time.Time
	used                      bool
}

func nonce() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
func begin(d Desktop, redirect string) (*flow, string, error) {
	u, e := url.Parse(redirect)
	if e != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.User != nil || u.Path != "/" || u.RawQuery != "" || u.Fragment != "" || d.id == "" {
		return nil, "", denied
	}
	f := &flow{d, nonce(), nonce(), redirect, time.Now().Add(3 * time.Minute), false}
	h := sha256.Sum256([]byte(f.verifier))
	q := url.Values{"client_id": {d.id}, "response_type": {"code"}, "scope": {Scope}, "access_type": {"offline"}, "prompt": {"consent"}, "redirect_uri": {redirect}, "state": {f.state}, "code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(h[:])}}
	return f, "https://accounts.google.com/o/oauth2/v2/auth?" + q.Encode(), nil
}

type grant struct {
	access, refresh, scope string
	expires                time.Time
}
type googleAPI interface {
	exchange(context.Context, string, url.Values) (grant, error)
	about(context.Context, string) (string, error)
}

func (f *flow) finish(ctx context.Context, api googleAPI, redirect string, q url.Values) (grant, string, error) {
	if f.used || !time.Now().Before(f.expires) || redirect != f.redirect || len(q["state"]) != 1 || q.Get("state") != f.state || q.Has("error") || len(q["code"]) != 1 || q.Get("code") == "" {
		return grant{}, "", denied
	}
	f.used = true
	g, e := api.exchange(ctx, tokenEndpoint, url.Values{"client_id": {f.client.id}, "client_secret": {f.client.secret}, "redirect_uri": {redirect}, "code": {q.Get("code")}, "code_verifier": {f.verifier}, "grant_type": {"authorization_code"}})
	if e != nil || g.scope != Scope || g.refresh == "" || g.access == "" || !time.Now().Before(g.expires) {
		return grant{}, "", denied
	}
	id, e := api.about(ctx, g.access)
	if e != nil || id == "" {
		return grant{}, "", denied
	}
	return g, id, nil
}
