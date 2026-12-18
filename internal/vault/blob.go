package vault

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"time"

	"ahasva/internal/backup"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/streaming"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blockblob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/container"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/lease"
	"github.com/google/uuid"
)

type Vault struct {
	c       *container.Client
	subject string
}
type Index struct{ Last, Backup, Complete, Verification string }
type Event struct {
	Run, Phase       string
	At               time.Time
	Processed, Total int
	Bytes            int64
}

func (v *Vault) Progress(ctx context.Context, run, phase string, n, total int, size int64) {
	ev := Event{run, phase, time.Now().UTC(), n, total, size}
	fmt.Println(ev)
	data, _ := json.Marshal(ev)
	logctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := v.c.NewBlockBlobClient("logs/latest").Upload(logctx, streaming.NopCloser(bytes.NewReader(data)), nil); err != nil {
		fmt.Println("progress log unavailable")
	}
}
func (v *Vault) Log(ctx context.Context) (Event, error) {
	var ev Event
	err := v.get(ctx, "logs/latest", &ev)
	if err == nil && (uuid.Validate(ev.Run) != nil || !regexp.MustCompile("^[a-z-]{1,30}$").MatchString(ev.Phase)) {
		return Event{}, Invalid
	}
	return ev, err
}

var Unavailable = errors.New("Blob request failed; check managed identity, RBAC propagation and network")
var Invalid = errors.New("invalid or inconsistent archive manifest")

func New(account, subject string, cred azcore.TokenCredential) (*Vault, error) {
	if !regexp.MustCompile("^ah[a-f0-9]{20}$").MatchString(account) || subject == "" {
		return nil, Invalid
	}
	var opts container.ClientOptions
	opts.Retry.MaxRetries = 5
	opts.Retry.TryTimeout = 10 * time.Minute
	c, e := container.NewClient("https://"+account+".blob.core.windows.net/backup", cred, &opts)
	if e != nil {
		return nil, Unavailable
	}
	return &Vault{c, subject}, nil
}
func code(err error) int {
	var e *azcore.ResponseError
	if errors.As(err, &e) {
		return e.StatusCode
	}
	return 0
}
func (v *Vault) Put(ctx context.Context, i backup.Item, r io.Reader) (backup.Entry, error) {
	e := backup.Entry{Item: i, Key: backup.Key(i.ID)}
	c := v.c.NewBlockBlobClient(e.Key)
	block := max(int64(8<<20), i.Size/49000+1)
	if block > 128<<20 {
		return e, errors.New("file exceeds worker block limit")
	}
	buf := make([]byte, block)
	sha, m := sha256.New(), md5.New()
	var ids []string
	prefix := uuid.NewString()
	for {
		n, err := io.ReadFull(r, buf)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return e, backup.Interrupted
		}
		if n == 0 {
			break
		}
		chunk := buf[:n]
		sha.Write(chunk)
		m.Write(chunk)
		e.Length += int64(n)
		id := base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("%s-%05d", prefix, len(ids))))
		sum := md5.Sum(chunk)
		_, err = c.StageBlock(ctx, id, streaming.NopCloser(bytes.NewReader(chunk)), &blockblob.StageBlockOptions{TransactionalValidation: blob.TransferValidationTypeMD5(sum[:])})
		if err != nil {
			return e, Unavailable
		}
		ids = append(ids, id)
	}
	e.Digest = fmt.Sprintf("%x", sha.Sum(nil))
	if i.Kind == "binary" && i.Size != e.Length || i.Kind != "binary" && e.Length == 0 || i.MD5 != "" && i.MD5 != fmt.Sprintf("%x", m.Sum(nil)) || i.SHA256 != "" && i.SHA256 != e.Digest {
		return e, backup.Damaged
	}
	resp, err := c.CommitBlockList(ctx, ids, &blockblob.CommitBlockListOptions{Metadata: map[string]*string{"sha256": &e.Digest}, HTTPHeaders: &blob.HTTPHeaders{BlobContentMD5: m.Sum(nil)}})
	if err != nil {
		return e, Unavailable
	}
	if resp.VersionID == nil || *resp.VersionID == "" {
		return e, errors.New("no blob version returned; check versioning")
	}
	e.Version = *resp.VersionID
	return e, nil
}
func (v *Vault) version(e backup.Entry) (*blob.Client, error) {
	if e.Key != backup.Key(e.ID) || e.Version == "" {
		return nil, Invalid
	}
	c, err := v.c.NewBlobClient(e.Key).WithVersionID(e.Version)
	if err != nil {
		return nil, Invalid
	}
	return c, nil
}
func (v *Vault) Check(ctx context.Context, e backup.Entry, full bool) error {
	c, err := v.version(e)
	if err != nil {
		return err
	}
	h, err := c.GetProperties(ctx, nil)
	if code(err) == 404 {
		return backup.Missing
	}
	if err != nil {
		return Unavailable
	}
	dig := h.Metadata["Sha256"]
	if dig == nil {
		dig = h.Metadata["sha256"]
	}
	if h.ContentLength == nil || *h.ContentLength != e.Length || dig == nil || *dig != e.Digest || e.MD5 != "" && fmt.Sprintf("%x", h.ContentMD5) != e.MD5 {
		return backup.Damaged
	}
	if full {
		return v.Read(ctx, e, io.Discard)
	}
	return nil
}
func (v *Vault) Read(ctx context.Context, e backup.Entry, dst io.Writer) error {
	c, err := v.version(e)
	if err != nil {
		return err
	}
	res, err := c.DownloadStream(ctx, nil)
	if code(err) == 404 {
		return backup.Missing
	}
	if err != nil {
		return Unavailable
	}
	r := res.NewRetryReader(ctx, nil)
	defer r.Close()
	return e.ValidateBytes(r, dst)
}
func (v *Vault) get(ctx context.Context, key string, out any) error {
	res, err := v.c.NewBlobClient(key).DownloadStream(ctx, nil)
	if code(err) == 404 {
		return backup.Missing
	}
	if err != nil {
		return Unavailable
	}
	r := res.NewRetryReader(ctx, nil)
	defer r.Close()
	dec := json.NewDecoder(r)
	if dec.Decode(out) != nil || dec.Decode(new(any)) != io.EOF {
		return Invalid
	}
	return nil
}
func (v *Vault) Index(ctx context.Context) (Index, error) {
	var idx Index
	err := v.get(ctx, "index", &idx)
	return idx, err
}

// RecoverSubject reads only the archive's own index and its referenced report.
func RecoverSubject(ctx context.Context, account string, cred azcore.TokenCredential) (string, error) {
	v, err := New(account, "recovery", cred)
	if err != nil {
		return "", err
	}
	idx, err := v.Index(ctx)
	if err != nil {
		return "", err
	}
	if uuid.Validate(idx.Last) != nil {
		return "", Invalid
	}
	var r backup.Report
	if err = v.get(ctx, "runs/"+idx.Last, &r); err != nil {
		return "", err
	}
	if r.Run != idx.Last || r.Schema != 1 || r.Subject == "" {
		return "", Invalid
	}
	return r.Subject, nil
}
func (v *Vault) Report(ctx context.Context, id string) (backup.Report, error) {
	var r backup.Report
	if uuid.Validate(id) != nil {
		return r, Invalid
	}
	if err := v.get(ctx, "runs/"+id, &r); err != nil {
		return r, err
	}
	if r.Run != id || r.Subject != v.subject || r.Schema != 1 {
		return r, Invalid
	}
	return r, nil
}
func (v *Vault) write(ctx context.Context, key string, val any, l *lease.BlobClient) error {
	b, err := json.Marshal(val)
	if err != nil {
		return Invalid
	}
	ac := &blob.AccessConditions{}
	if l == nil {
		wild := azcore.ETag("*")
		ac.ModifiedAccessConditions = &blob.ModifiedAccessConditions{IfNoneMatch: &wild}
	} else {
		ac.LeaseAccessConditions = &blob.LeaseAccessConditions{LeaseID: l.LeaseID()}
	}
	_, err = v.c.NewBlockBlobClient(key).Upload(ctx, streaming.NopCloser(bytes.NewReader(b)), &blockblob.UploadOptions{AccessConditions: ac, TransactionalValidation: blob.TransferValidationTypeComputeCRC64()})
	return err
}

// Publish the index under its renewable lease only after durable run creation.
// A worker that loses the lease cannot advance the index.
func (v *Vault) Execute(ctx context.Context, mode, run string, connect func(context.Context) (backup.Source, error)) (backup.Report, error) {
	r := backup.Report{Schema: 1, Run: run, Mode: mode, Started: time.Now().UTC(), Subject: v.subject, Status: "failed"}
	if _, e := v.Index(ctx); errors.Is(e, backup.Missing) {
		if err := v.write(ctx, "index", Index{}, nil); err != nil && code(err) != 409 && code(err) != 412 {
			return r, Unavailable
		}
	} else if e != nil {
		return r, e
	}
	lock, err := lease.NewBlobClient(v.c.NewBlobClient("index"), nil)
	if err != nil {
		return r, Unavailable
	}
	if _, err = lock.AcquireLease(ctx, 60, nil); err != nil {
		if code(err) == 409 {
			return r, errors.New("overlap rejected; another execution holds the lease")
		}
		return r, Unavailable
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(18 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				renew, stop := context.WithTimeout(ctx, 20*time.Second)
				_, e := lock.RenewLease(renew, nil)
				stop()
				if e != nil {
					cancel()
					return
				}
			}
		}
	}()
	defer func() {
		cancel()
		<-done
		end, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		lock.ReleaseLease(end, nil)
	}()
	idx, err := v.Index(ctx)
	if err != nil {
		return r, err
	}
	r.Previous = idx.Last
	v.Progress(ctx, run, "starting", 0, 0, 0)
	var prior backup.Report
	if idx.Backup != "" {
		prior, err = v.Report(ctx, idx.Backup)
		if err != nil {
			return r, err
		}
		// A header-only check cannot clear a known content verification failure.
		if idx.Verification != "" {
			check, e := v.Report(ctx, idx.Verification)
			if e != nil {
				return r, e
			}
			if check.Base == prior.Run && check.Status != "complete" {
				bad := map[string]bool{}
				for _, item := range check.Entries {
					if item.Reason == backup.Damaged.Error() || item.Reason == backup.Missing.Error() {
						bad[item.ID] = true
					}
				}
				for n, item := range prior.Entries {
					if bad[item.ID] && mode != "full" {
						prior.Entries[n].Reason = "failed previous content verification"
					}
				}
			}
		}
	}
	src, err := connect(ctx)
	if err != nil {
		r.Reason = err.Error()
	} else {
		r.Execute(ctx, src, v, prior)
	}
	r.Finished = time.Now().UTC()
	if v.write(ctx, "runs/"+r.Run, r, nil) != nil {
		return r, errors.New("cannot commit run manifest")
	}
	idx.Last = r.Run
	if mode == "backup" {
		if r.Status != "failed" {
			idx.Backup = r.Run
		}
		if r.Status == "complete" {
			idx.Complete = r.Run
		}
	} else {
		idx.Verification = r.Run
	}
	if v.write(ctx, "index", idx, lock) != nil {
		return r, errors.New("index commit failed or lease lost")
	}
	v.Progress(ctx, run, r.Status, len(r.Entries), len(r.Entries), r.Bytes)
	return r, nil
}
