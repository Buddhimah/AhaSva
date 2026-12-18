package restore

import (
	"ahasva/internal/backup"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

type Reader interface {
	Read(context.Context, backup.Entry, io.Writer) error
}
type mapping struct{ ID, Original, Relative, Version, Digest string }

func safe(name string, index int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%05d-", index)
	for _, r := range name {
		if b.Len() > 84 {
			break
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("._- ", r) {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return strings.TrimRight(b.String(), ". ")
}

// Always create a new destination tree. Re-read the closed local file before
// reporting recovery, even when the network stream itself was verified.
func Restore(ctx context.Context, v Reader, r backup.Report, id, dir string) (string, error) {
	if dir == "" || r.Mode != "backup" || r.Status == "failed" {
		return "", errors.New("select a backup and destination")
	}
	children := map[string][]int{}
	index := map[string]int{}
	for n, e := range r.Entries {
		if _, ok := index[e.ID]; ok || e.ID == "" {
			return "", errors.New("invalid ID in manifest")
		}
		index[e.ID] = n
		children[e.Parent] = append(children[e.Parent], n)
	}
	roots := children[""]
	if id != "" {
		n, ok := index[id]
		if !ok || !r.Entries[n].Valid() {
			return "", errors.New("no recoverable item with this ID")
		}
		roots = []int{n}
	}
	var paths []mapping
	seen := map[int]bool{}
	var walk func(int, string) error
	walk = func(n int, base string) error {
		e := r.Entries[n]
		if seen[n] || e.Kind != "folder" && len(children[e.ID]) > 0 {
			return errors.New("invalid manifest tree")
		}
		seen[n] = true
		if e.Kind == "shortcut" && e.Outcome == "excluded" {
			return nil
		}
		if !e.Valid() {
			return fmt.Errorf("unavailable item %q; choose another run or a verified item", e.ID)
		}
		name := safe(e.Name, n)
		if e.Kind != "binary" && e.Kind != "folder" {
			name += "." + e.Kind
		}
		rel := filepath.Join(base, name)
		paths = append(paths, mapping{e.ID, e.Name, rel, e.Version, e.Digest})
		for _, child := range children[e.ID] {
			if err := walk(child, rel); err != nil {
				return err
			}
		}
		return nil
	}
	for _, n := range roots {
		if err := walk(n, ""); err != nil {
			return "", err
		}
	}
	if id == "" && (len(seen) != len(index) || r.Status != "complete") {
		return "", errors.New("full restore requires a complete tree")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	out, err := os.MkdirTemp(dir, "Ahasva-")
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(out)
	if err != nil {
		return out, err
	}
	defer root.Close()
	for _, p := range paths {
		e := r.Entries[index[p.ID]]
		if e.Kind == "folder" {
			if err = root.Mkdir(p.Relative, 0700); err != nil {
				return out, err
			}
			continue
		}
		f, err := root.OpenFile(p.Relative, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return out, err
		}
		err = v.Read(ctx, e, f)
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
		if err == nil {
			var check *os.File
			check, err = root.Open(p.Relative)
			if err == nil {
				err = e.ValidateBytes(check, io.Discard)
				check.Close()
			}
		}
		if err != nil {
			root.Remove(p.Relative)
			return out, fmt.Errorf("restore of %q failed: %w", p.ID, err)
		}
		fmt.Printf("Verified %q SHA-256 %s\n", p.ID, e.Digest)
	}
	f, err := root.OpenFile("mapping.json", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return out, err
	}
	if err = json.NewEncoder(f).Encode(paths); err != nil {
		f.Close()
		return out, err
	}
	return out, f.Close()
}
