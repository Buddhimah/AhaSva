package auth

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type googleHTTP struct{ transport http.RoundTripper }

func (g googleHTTP) request(req *http.Request, out any) error {
	c := http.Client{Timeout: 15 * time.Second, Transport: g.transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Do(req)
	if err != nil {
		return denied
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return denied
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 65537))
	if err != nil || len(b) > 65536 || json.Unmarshal(b, out) != nil {
		return denied
	}
	return nil
}
func (g googleHTTP) exchange(ctx context.Context, endpoint string, form url.Values) (grant, error) {
	if endpoint != tokenEndpoint {
		return grant{}, denied
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return grant{}, denied
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var t struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Scope   string
		TTL     int    `json:"expires_in"`
		Type    string `json:"token_type"`
	}
	if g.request(req, &t) != nil || t.TTL <= 0 || t.TTL > 86400 || !strings.EqualFold(t.Type, "Bearer") {
		return grant{}, denied
	}
	return grant{t.Access, t.Refresh, t.Scope, time.Now().Add(time.Duration(t.TTL) * time.Second)}, nil
}
func (g googleHTTP) about(ctx context.Context, access string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.googleapis.com/drive/v3/about?fields=user%28permissionId%29", nil)
	if err != nil {
		return "", denied
	}
	req.Header.Set("Authorization", "Bearer "+access)
	var v struct{ User struct{ PermissionID string } }
	if g.request(req, &v) != nil || v.User.PermissionID == "" {
		return "", denied
	}
	return v.User.PermissionID, nil
}
func (g googleHTTP) refresh(ctx context.Context, d Desktop, old grant, subject string) (grant, error) {
	if old.scope != Scope || old.refresh == "" || subject == "" {
		return grant{}, denied
	}
	next, err := g.exchange(ctx, tokenEndpoint, url.Values{"client_id": {d.id}, "client_secret": {d.secret}, "refresh_token": {old.refresh}, "grant_type": {"refresh_token"}})
	if err != nil || next.scope != Scope || next.access == "" || (next.refresh != "" && next.refresh != old.refresh) {
		return grant{}, denied
	}
	id, err := g.about(ctx, next.access)
	if err != nil || id != subject {
		return grant{}, denied
	}
	next.refresh = old.refresh
	return next, nil
}

// authorize consumes a single callback on an ephemeral IPv4 loopback listener.
func authorize(ctx context.Context, d Desktop, api googleAPI, open func(string) error, result *Credentials) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return denied
	}
	defer ln.Close()
	host := ln.Addr().String()
	redirect := "http://" + host + "/"
	f, link, err := begin(d, redirect)
	if err != nil {
		return denied
	}
	replies := make(chan url.Values, 1)
	server := http.Server{ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, MaxHeaderBytes: 8192, ErrorLog: log.New(io.Discard, "", 0)}
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || r.Host != host || r.Method != "GET" || r.URL.EscapedPath() != "/" || r.URL.IsAbs() || len(q["state"]) != 1 || q.Get("state") != f.state {
			w.WriteHeader(400)
			return
		}
		select {
		case replies <- q:
			io.WriteString(w, "Return to Ahasva to check the result.")
		default:
			w.WriteHeader(409)
		}
	})
	done := make(chan struct{})
	go func() { defer close(done); server.Serve(ln) }()
	defer server.Close()
	if open(link) != nil {
		return denied
	}
	select {
	case <-done:
		return denied
	case <-ctx.Done():
		return denied
	case q := <-replies:
		g, id, err := f.finish(ctx, api, redirect, q)
		if err == nil {
			*result = Credentials{d.id, d.secret, g.refresh, id}
		}
		return err
	}
}
