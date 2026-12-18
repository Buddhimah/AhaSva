package backup

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"time"
)

// Parent is empty only for a child of the My Drive root.
type Item struct {
	ID, Parent, Name, MIME, Kind, Modified, MD5, SHA256, Target string
	Size, Revision                                              int64
	Restricted                                                  bool
}
type Entry struct {
	Item
	Key, Version, Digest, Outcome, Reason string
	Length                                int64
	At                                    time.Time
}
type Report struct {
	Schema                                                                  int
	Run, Previous, Base, Mode, Subject, Status, Reason                      string
	Started, Finished                                                       time.Time
	Copied, Skipped, Verified, Missing, Changed, Failed, Excluded, Retained int
	Bytes                                                                   int64
	Entries                                                                 []Entry
}
type Source interface {
	Inventory(context.Context) ([]Item, error)
	Open(context.Context, Item) (io.ReadCloser, error)
}
type Store interface {
	Put(context.Context, Item, io.Reader) (Entry, error)
	Check(context.Context, Entry, bool) error
	Progress(context.Context, string, string, int, int, int64)
}

var Missing = errors.New("blob version missing")
var Damaged = errors.New("content checksum or size mismatch")
var Interrupted = errors.New("Drive stream interrupted")

func Key(id string) string {
	return "by-id/" + base64.RawURLEncoding.EncodeToString([]byte(id)) + "/content"
}
func (e Entry) Valid() bool {
	if e.ID == "" || e.Reason != "" {
		return false
	}
	switch e.Kind {
	case "folder":
		return e.Outcome == "metadata"
	case "binary", "docx", "xlsx", "pptx":
		return e.Key == Key(e.ID) && e.Version != "" && len(e.Digest) == 64 && e.Length >= 0 && (e.Kind != "binary" || e.Length == e.Size)
	}
	return false
}
func (e Entry) ValidateBytes(src io.Reader, dst io.Writer) error {
	sha, m := sha256.New(), md5.New()
	n, err := io.Copy(io.MultiWriter(dst, sha, m), src)
	if err != nil {
		return errors.New("cannot read or write restored bytes")
	}
	if n != e.Length || fmt.Sprintf("%x", sha.Sum(nil)) != e.Digest || e.SHA256 != "" && e.SHA256 != e.Digest || e.MD5 != "" && fmt.Sprintf("%x", m.Sum(nil)) != e.MD5 {
		return Damaged
	}
	return nil
}
func copyItem(ctx context.Context, s Source, b Store, i Item) (Entry, error) {
	for attempt := 0; ; attempt++ {
		reader, err := s.Open(ctx, i)
		if err != nil {
			return Entry{}, err
		}
		entry, err := b.Put(ctx, i, reader)
		reader.Close()
		if !errors.Is(err, Interrupted) || attempt == 2 {
			return entry, err
		}
		select {
		case <-ctx.Done():
			return Entry{}, Interrupted
		case <-time.After(time.Second << attempt):
		}
	}
}
func process(ctx context.Context, s Source, b Store, r *Report, i Item, old Entry) Entry {
	e := Entry{Item: i, Outcome: "failed"}
	if r.Mode != "backup" && old.Valid() && old.Item != i {
		r.Changed++
		e.Reason = "source changed since backup"
		if old.Kind != "folder" {
			if err := b.Check(ctx, old, r.Mode == "full"); err != nil {
				e.Reason += "; " + err.Error()
				if errors.Is(err, Missing) {
					r.Missing++
				}
			}
		}
		return e
	}
	switch {
	case i.Kind == "shortcut":
		e.Outcome = "excluded"
		r.Excluded++
		return e
	case i.Kind == "unsupported":
		e.Reason = "unsupported native format"
		return e
	case i.Restricted && i.Kind != "folder":
		e.Reason = "download or export restricted"
		return e
	case r.Mode != "backup" && old.ID == "":
		e.Reason = "new since backup"
		r.Changed++
		return e
	case r.Mode != "backup" && old.Item != i:
		e.Reason = "source changed since backup"
		r.Changed++
		return e
	case i.Kind == "folder":
		e.Outcome = "metadata"
		return e
	}
	sameBytes := i.Kind == "binary" && old.Kind == "binary" && i.Size == old.Size && i.SHA256 != "" && i.SHA256 == old.Digest
	if (old.Item == i || sameBytes && r.Mode == "backup") && old.Valid() {
		err := b.Check(ctx, old, r.Mode == "full")
		if err == nil {
			old.Item = i
			old.Outcome = "unchanged"
			r.Skipped++
			return old
		}
		if r.Mode != "backup" || !errors.Is(err, Missing) && !errors.Is(err, Damaged) {
			if errors.Is(err, Missing) {
				r.Missing++
			}
			e.Reason = err.Error()
			return e
		}
	}
	if r.Mode != "backup" {
		e.Reason = "no verified version in backup"
		r.Missing++
		return e
	}
	out, err := copyItem(ctx, s, b, i)
	if err == nil {
		err = b.Check(ctx, out, false)
	}
	if err != nil {
		e.Reason = err.Error()
		if errors.Is(err, Missing) {
			r.Missing++
		}
		return e
	}
	out.Outcome = "copied"
	r.Copied++
	r.Bytes += out.Length
	return out
}

// Compare two complete, ID-based walks. This detects drift, not snapshot isolation.
func (r *Report) Execute(ctx context.Context, s Source, b Store, prior Report) {
	r.Status = "failed"
	r.Base = prior.Run
	if r.Mode != "backup" && prior.Run == "" {
		r.Reason = "no backup to verify"
		return
	}
	items, err := s.Inventory(ctx)
	if err != nil {
		r.Reason = err.Error()
		return
	}
	old := map[string]Entry{}
	b.Progress(ctx, r.Run, "processing", 0, len(items), 0)
	for _, e := range prior.Entries {
		old[e.ID] = e
	}
	for n, i := range items {
		if ctx.Err() != nil {
			r.Reason = "execution interrupted"
			return
		}
		e := process(ctx, s, b, r, i, old[i.ID])
		delete(old, i.ID)
		e.At = time.Now().UTC()
		r.Entries = append(r.Entries, e)
		if (n+1)%100 == 0 {
			b.Progress(ctx, r.Run, "processing", n+1, len(items), r.Bytes)
		}
	}
	for _, e := range old {
		if !e.Valid() {
			continue
		}
		r.Retained++
		if r.Mode != "backup" {
			e.Outcome = "retained"
			e.Reason = "removed from source since backup"
			if e.Kind != "folder" {
				if err := b.Check(ctx, e, r.Mode == "full"); err != nil {
					e.Reason = err.Error()
					r.Missing++
				}
			}
			r.Entries = append(r.Entries, e)
			r.Changed++
		}
	}
	b.Progress(ctx, r.Run, "checking-inventory", len(items), len(items), r.Bytes)
	final, err := s.Inventory(ctx)
	if err != nil {
		r.Reason = err.Error()
		return
	}
	current := map[string]Item{}
	for _, i := range final {
		current[i.ID] = i
	}
	for n := range r.Entries {
		e := &r.Entries[n]
		if e.Outcome != "retained" && current[e.ID] != e.Item {
			r.Changed++
			e.Outcome = "failed"
			e.Reason = "source changed during run"
		}
		delete(current, e.ID)
		if e.Outcome == "excluded" {
			continue
		}
		if e.Valid() {
			r.Verified++
		} else {
			r.Failed++
		}
	}
	for _, i := range current {
		r.Entries = append(r.Entries, Entry{Item: i, Outcome: "failed", Reason: "appeared during run", At: time.Now().UTC()})
		r.Failed++
		r.Changed++
	}
	r.Status = "complete"
	if r.Failed != 0 || r.Missing != 0 || r.Changed != 0 || r.Mode != "backup" && prior.Status != "complete" {
		r.Status = "partial"
	}
}
func (r Report) Summary() string {
	return fmt.Sprintf("%s %q %q at %s | copied %d (%d bytes), unchanged %d, verified %d, missing %d, changed %d, failures %d, retained %d, shortcuts %d %q", r.Run, r.Mode, r.Status, r.Finished.Format(time.RFC3339), r.Copied, r.Bytes, r.Skipped, r.Verified, r.Missing, r.Changed, r.Failed, r.Retained, r.Excluded, r.Reason)
}
