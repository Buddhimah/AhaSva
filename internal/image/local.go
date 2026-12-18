//go:build !bundled

package image

import (
	"os"
	"path/filepath"
)

func worker() ([]byte, error) {
	p, e := os.Executable()
	if e != nil {
		return nil, e
	}
	return os.ReadFile(filepath.Join(filepath.Dir(p), "worker"))
}
