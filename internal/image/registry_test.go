//go:build bundled

package image

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

func TestPackPublishAndPull(t *testing.T) {
	server := httptest.NewServer(registry.New())
	defer server.Close()
	host := strings.TrimPrefix(server.URL, "http://")
	img, err := Build()
	if err != nil {
		t.Fatal(err)
	}
	if err = img.Push(context.Background(), host, "local-test"); err != nil {
		t.Fatal(err)
	}
	ref, err := name.NewDigest(host + "/ahasva/worker@" + img.Digest)
	if err != nil {
		t.Fatal(err)
	}
	got, err := remote.Image(ref)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := got.ConfigFile()
	if err != nil || cfg.OS != "linux" || cfg.Architecture != "amd64" || cfg.Config.User != "65532:65532" || strings.Join(cfg.Config.Entrypoint, " ") != "/worker" {
		t.Fatal("image configuration", err)
	}
	layers, err := got.Layers()
	if err != nil || len(layers) != 1 {
		t.Fatal(err)
	}
	stream, err := layers[0].Uncompressed()
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	tr := tar.NewReader(stream)
	h, err := tr.Next()
	if err != nil || h.Name != "worker" || h.Mode != 0555 {
		t.Fatal(err)
	}
	b, err := io.ReadAll(tr)
	if err != nil || !bytes.Equal(b, executable) {
		t.Fatal("pulled worker mismatch", err)
	}
	if _, err = tr.Next(); err != io.EOF {
		t.Fatal("unexpected additional layer content")
	}
	t.Log("pulled by digest", img.Digest)
}
