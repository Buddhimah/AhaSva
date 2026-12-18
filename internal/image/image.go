package image

import (
	"archive/tar"
	"bytes"
	"context"
	"debug/elf"
	"errors"
	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
	"io"
)

type Image struct {
	img    v1.Image
	Digest string
}

func Build() (*Image, error) {
	b, e := worker()
	if e != nil {
		return nil, errors.New("worker missing; run the release build")
	}
	f, e := elf.NewFile(bytes.NewReader(b))
	if e != nil || f.Machine != elf.EM_X86_64 {
		return nil, errors.New("need Linux amd64 worker")
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if e = tw.WriteHeader(&tar.Header{Name: "worker", Mode: 0555, Size: int64(len(b))}); e != nil {
		return nil, e
	}
	if _, e = tw.Write(b); e != nil {
		return nil, e
	}
	if e = tw.Close(); e != nil {
		return nil, e
	}
	layer, e := tarball.LayerFromOpener(func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(buf.Bytes())), nil }, tarball.WithCompressedCaching)
	if e != nil {
		return nil, e
	}
	img, e := mutate.AppendLayers(empty.Image, layer)
	if e != nil {
		return nil, e
	}
	cfg, e := img.ConfigFile()
	if e != nil {
		return nil, e
	}
	cfg.OS = "linux"
	cfg.Architecture = "amd64"
	cfg.Config.User = "65532:65532"
	cfg.Config.Entrypoint = []string{"/worker"}
	img, e = mutate.ConfigFile(img, cfg)
	if e != nil {
		return nil, e
	}
	h, e := img.Digest()
	if e != nil {
		return nil, e
	}
	return &Image{img, h.String()}, nil
}
func (i *Image) Export(path string) error {
	tag, e := name.NewTag("ahasva/worker:local")
	if e != nil {
		return e
	}
	return tarball.WriteToFile(path, tag, i.img)
}
func (i *Image) Push(ctx context.Context, registry, token string) error {
	ref, e := name.NewTag(registry+"/ahasva/worker:build-"+i.Digest[7:], name.StrictValidation)
	if e != nil || token == "" {
		return errors.New("invalid registry authorization")
	}
	opts := []remote.Option{remote.WithContext(ctx), remote.WithAuth(&authn.Basic{Username: "00000000-0000-0000-0000-000000000000", Password: token})}
	if remote.Write(ref, i.img, opts...) != nil {
		return errors.New("ACR upload failed; check AcrPush and registry networking")
	}
	desc, e := remote.Get(ref, opts...)
	if e != nil || desc.Digest.String() != i.Digest {
		return errors.New("ACR digest readback failed")
	}
	return nil
}
