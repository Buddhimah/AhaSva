package auth

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"google.golang.org/api/drive/v3"
	"google.golang.org/api/option"
)

func TestSDKReadOnlyWalkAndExports(t *testing.T) {
	ctx := context.Background()
	seen := map[string]bool{}
	tr := transport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.Host != "www.googleapis.com" {
			t.Fatal("unexpected Drive access")
		}
		q := r.URL.Query()
		var body string
		switch r.URL.Path {
		case "/drive/v3/files/root":
			body = `{"id":"myroot"}`
		case "/drive/v3/files":
			if q.Get("corpora") != "user" || q.Get("spaces") != "drive" {
				t.Fatal(q)
			}
			parent := "myroot"
			if strings.HasPrefix(q.Get("q"), "'folder'") {
				parent = "folder"
			}
			if q.Get("q") != "'"+parent+"' in parents and trashed = false" {
				t.Fatal(q)
			}
			switch {
			case parent == "folder":
				body = `{"files":[{"id":"s","name":"same","parents":["folder"],"mimeType":"application/vnd.google-apps.spreadsheet","version":"2","capabilities":{"canDownload":true}},{"id":"p","name":"same","parents":["folder"],"mimeType":"application/vnd.google-apps.presentation","version":"3","capabilities":{"canDownload":true}}]}`
			case q.Get("pageToken") == "next":
				body = `{"files":[{"id":"d","name":"same","parents":["myroot"],"mimeType":"application/vnd.google-apps.document","version":"1","capabilities":{"canDownload":true}}]}`
			default:
				body = `{"nextPageToken":"next","files":[{"id":"folder","name":"same","parents":["myroot"],"mimeType":"application/vnd.google-apps.folder","version":"1"}]}`
			}
		default:
			if !strings.HasSuffix(r.URL.Path, "/export") {
				t.Fatal(r.URL.Path)
			}
			seen[q.Get("mimeType")] = true
			body = "test"
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})
	svc, e := drive.NewService(ctx, option.WithHTTPClient(&http.Client{Transport: tr}))
	if e != nil {
		t.Fatal(e)
	}
	d := Drive{svc}
	items, e := d.Inventory(ctx)
	if e != nil || len(items) != 4 {
		t.Fatalf("inventory %v %v", items, e)
	}
	for _, item := range items[1:] {
		r, e := d.Open(ctx, item)
		if e != nil {
			t.Fatal(e)
		}
		r.Close()
		if !seen[formats[item.Kind]] {
			t.Fatal(item)
		}
	}
	if len(seen) != 3 {
		t.Fatal("did not export all formats")
	}
}
func TestQuotaRetryAndHostGuard(t *testing.T) {
	saved := http.DefaultTransport
	defer func() { http.DefaultTransport = saved }()
	count := 0
	http.DefaultTransport = transport(func(r *http.Request) (*http.Response, error) {
		count++
		status := 429
		if count == 2 {
			status = 200
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(fmt.Sprint(status))), Header: http.Header{"Retry-After": []string{"1"}}}, nil
	})
	tr := &transportAuth{token: grant{access: "test", expires: time.Now().Add(time.Hour)}}
	req, _ := http.NewRequest("GET", "https://www.googleapis.com/drive/v3/files", nil)
	res, e := tr.RoundTrip(req)
	if e != nil || res.StatusCode != 200 || count != 2 {
		t.Fatal(e)
	}
	res.Body.Close()
	req.URL.Host = "invalid.example"
	if _, e = tr.RoundTrip(req); e == nil || count != 2 {
		t.Fatal("credential forwarding")
	}
}
