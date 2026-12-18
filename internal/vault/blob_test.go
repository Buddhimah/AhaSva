package vault

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"ahasva/internal/backup"
	"ahasva/internal/restore"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/container"
	"github.com/google/uuid"
)

type fixture struct {
	items  []backup.Item
	data   map[string][]byte
	change bool
	calls  int
}

func (s *fixture) Inventory(context.Context) ([]backup.Item, error) {
	s.calls++
	if s.change && s.calls%2 == 0 {
		s.items[1].Revision++
	}
	return append([]backup.Item{}, s.items...), nil
}
func (s *fixture) Open(_ context.Context, i backup.Item) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(s.data[i.ID])), nil
}

type record struct {
	bytes       []byte
	digest, md5 string
}
type storage struct {
	sync.Mutex
	blocks []byte
	puts   int
	files  map[string]record
	lease  string
}

func (s *storage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Lock()
	defer s.Unlock()
	path := r.URL.Path
	if r.URL.Query().Get("comp") == "lease" {
		switch r.Header.Get("x-ms-lease-action") {
		case "acquire":
			if s.lease != "" {
				w.WriteHeader(409)
				return
			}
			s.lease = r.Header.Get("x-ms-proposed-lease-id")
			w.Header().Set("x-ms-lease-id", s.lease)
			w.WriteHeader(201)
		case "release":
			s.lease = ""
			w.WriteHeader(200)
		default:
			w.WriteHeader(200)
		}
		return
	}
	if r.Method == "PUT" {
		b, _ := io.ReadAll(r.Body)
		switch r.URL.Query().Get("comp") {
		case "block":
			sum := md5.Sum(b)
			if r.Header.Get("Content-MD5") != base64.StdEncoding.EncodeToString(sum[:]) {
				w.WriteHeader(400)
				return
			}
			s.blocks = append(s.blocks, b...)
			s.puts++
		case "blocklist":
			version := fmt.Sprintf("2026-01-01T00:00:%02d.0000000Z", s.puts)
			w.Header().Set("x-ms-version-id", version)
			s.files[path+version] = record{s.blocks, r.Header.Get("x-ms-meta-sha256"), r.Header.Get("x-ms-blob-content-md5")}
			s.blocks = nil
		default:
			if _, ok := s.files[path]; ok && r.Header.Get("If-None-Match") == "*" {
				w.WriteHeader(412)
				return
			}
			if strings.HasSuffix(path, "/index") && s.lease != r.Header.Get("x-ms-lease-id") {
				w.WriteHeader(412)
				return
			}
			s.files[path] = record{bytes: b}
		}
		w.WriteHeader(201)
		return
	}
	f, ok := s.files[path+r.URL.Query().Get("versionid")]
	if !ok {
		w.WriteHeader(404)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(f.bytes)))
	if f.digest != "" {
		w.Header().Set("x-ms-meta-sha256", f.digest)
		w.Header().Set("Content-MD5", f.md5)
	}
	if r.Method != "HEAD" {
		w.Write(f.bytes)
	}
}
func TestArchiveLifecycle(t *testing.T) {
	server := &storage{files: map[string]record{}}
	ts := httptest.NewServer(server)
	defer ts.Close()
	c, e := container.NewClientWithNoCredential(ts.URL+"/backup", nil)
	if e != nil {
		t.Fatal(e)
	}
	v := &Vault{c, "subject"}
	ctx := context.Background()
	big := bytes.Repeat([]byte{0xab}, 9<<20)
	src := &fixture{items: []backup.Item{
		{ID: "rootFolder", Kind: "folder", Name: "../CON"},
		{ID: "one", Parent: "rootFolder", Kind: "binary", Name: "résumé.txt", Size: int64(len(big)), MD5: fmt.Sprintf("%x", md5.Sum(big))},
		{ID: "two", Parent: "rootFolder", Kind: "binary", Name: "résumé.txt", Size: 2},
		{ID: "doc", Parent: "rootFolder", Kind: "docx", Name: "CON"},
		{ID: "empty", Kind: "folder", Name: ".."},
		{ID: "shortcut", Kind: "shortcut", Name: "a", Target: "one"},
	}, data: map[string][]byte{"one": big, "two": []byte("ok"), "doc": []byte("export")}}
	connect := func(context.Context) (backup.Source, error) { return src, nil }
	run := func(mode, status string) backup.Report {
		t.Helper()
		r, err := v.Execute(ctx, mode, uuid.NewString(), connect)
		if err != nil || r.Status != status {
			t.Fatalf("%v %s %+v", err, r.Summary(), r.Entries)
		}
		idx, err := v.Index(ctx)
		if err != nil || idx.Last != r.Run {
			t.Fatal("not committed", err)
		}
		return r
	}
	server.lease = "occupied"
	if _, err := v.Execute(ctx, "backup", uuid.NewString(), connect); err == nil || !strings.Contains(err.Error(), "overlap") {
		t.Fatal(err)
	}
	server.Lock()
	server.lease = ""
	server.Unlock()
	first := run("backup", "complete")
	if first.Copied != 3 || first.Excluded != 1 || server.puts != 4 {
		t.Fatal(first.Summary())
	}
	if run("backup", "complete").Skipped != 3 || server.puts != 4 {
		t.Fatal("unchanged files uploaded")
	}
	run("full", "complete")
	parent := t.TempDir()
	out, err := restore.Restore(ctx, v, first, "", parent)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(out, "mapping.json"))
	if err != nil {
		t.Fatal(err)
	}
	var mapping []struct{ ID, Relative string }
	if json.Unmarshal(b, &mapping) != nil || len(mapping) != 5 {
		t.Fatal(string(b))
	}
	for _, m := range mapping {
		if !filepath.IsLocal(m.Relative) {
			t.Fatal(m)
		}
		if data, ok := src.data[m.ID]; ok {
			got, e := os.ReadFile(filepath.Join(out, m.Relative))
			if e != nil || !bytes.Equal(got, data) {
				t.Fatal("restore mismatch", e)
			}
			t.Logf("matched %s %x", m.ID, sha256.Sum256(got))
		}
	}
	src.items[2].Revision++
	src.data["two"] = []byte("v2")
	if run("full", "partial").Changed != 1 {
		t.Fatal("stale source")
	}
	if run("backup", "complete").Copied != 1 {
		t.Fatal("changed item")
	}
	src.items = src.items[:3]
	if run("backup", "complete").Retained != 2 {
		t.Fatal("retained")
	}
	recovered, e := restore.Restore(ctx, v, first, "two", parent)
	if e != nil || out == recovered {
		t.Fatal(e)
	}
	src.change = true
	run("backup", "partial")
	src.change = false
	src.items[2].Restricted = true
	run("backup", "partial")
	src.items[2].Restricted = false
	last := run("backup", "complete")
	key := "/backup/" + last.Entries[1].Key + last.Entries[1].Version
	server.Lock()
	server.files[key].bytes[0] ^= 1
	server.Unlock()
	run("full", "partial")
	if _, e = restore.Restore(ctx, v, last, "one", parent); e == nil {
		t.Fatal("corrupt bytes restored")
	}
	server.Lock()
	delete(server.files, key)
	server.Unlock()
	if run("verify", "partial").Missing != 1 {
		t.Fatal("missing blob undetected")
	}
}
