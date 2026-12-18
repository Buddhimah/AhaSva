package auth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"ahasva/internal/backup"
	"github.com/pkg/browser"
	"google.golang.org/api/drive/v3"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
)

type Credentials struct{ Client, Secret, Refresh, Subject string }

var Revoked = errors.New("Google refresh or identity check failed; use reconnect and check OAuth testing expiry, consent and Drive API access")

func Login(ctx context.Context, path string) (Credentials, string, error) {
	f, e := os.Open(path)
	if e != nil {
		return Credentials{}, "", errors.New("cannot read Google Desktop client file")
	}
	defer f.Close()
	d, e := Import(f)
	if e != nil {
		return Credentials{}, "", errors.New("expected a downloaded Desktop app OAuth JSON")
	}
	var c Credentials
	if e = authorize(ctx, d, googleHTTP{}, browser.OpenURL, &c); e != nil {
		return Credentials{}, "", errors.New("Google sign-in failed; check browser consent, test audience, Drive API and exact drive.readonly grant")
	}
	_, email, e := Connect(ctx, c)
	return c, email, e
}

type transportAuth struct {
	mu    sync.Mutex
	c     Credentials
	token grant
}

func (t *transportAuth) access(ctx context.Context) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if time.Until(t.token.expires) < 2*time.Minute {
		c := t.c
		g, e := (googleHTTP{}).refresh(ctx, Desktop{c.Client, c.Secret}, grant{refresh: c.Refresh, scope: Scope}, c.Subject)
		if e != nil {
			return "", Revoked
		}
		t.token = g
	}
	return t.token.access, nil
}
func (t *transportAuth) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != "GET" || req.URL.Scheme != "https" || req.URL.Host != "www.googleapis.com" {
		return nil, denied
	}
	ctx := req.Context()
	for i := 0; ; i++ {
		token, e := t.access(ctx)
		if e != nil {
			return nil, e
		}
		r := req.Clone(ctx)
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Accept-Encoding", "identity")
		res, e := http.DefaultTransport.RoundTrip(r)
		if i == 4 || e == nil && res.StatusCode != 429 && res.StatusCode < 500 {
			return res, e
		}
		wait := time.Second << i
		if res != nil {
			res.Body.Close()
			h := res.Header.Get("Retry-After")
			if n, err := strconv.Atoi(h); err == nil && n > 0 {
				if n > 3600 {
					return nil, errors.New("quota delay exceeds one hour")
				}
				wait = max(wait, time.Duration(n)*time.Second)
			} else if date, err := http.ParseTime(h); err == nil {
				wait = max(wait, time.Until(date))
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait + time.Duration(rand.IntN(500))*time.Millisecond):
		}
	}
}

type Drive struct{ svc *drive.Service }

func Connect(ctx context.Context, c Credentials) (*Drive, string, error) {
	if c.Client == "" || c.Secret == "" || c.Subject == "" || c.Refresh == "" {
		return nil, "", Revoked
	}
	tr := &transportAuth{c: c}
	svc, e := drive.NewService(ctx, option.WithHTTPClient(&http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}))
	if e != nil {
		return nil, "", Revoked
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	a, e := svc.About.Get().Fields("user(permissionId,emailAddress)").Context(ctx).Do()
	if e != nil || a.User == nil || a.User.PermissionId != c.Subject || a.User.EmailAddress == "" {
		return nil, "", Revoked
	}
	return &Drive{svc}, a.User.EmailAddress, nil
}

const fields = "id,name,mimeType,version,size,md5Checksum,sha256Checksum,modifiedTime,parents,trashed,driveId,capabilities(canDownload),shortcutDetails(targetId)"

var valid = regexp.MustCompile("^[a-zA-Z0-9_-]{1,256}$")
var formats = map[string]string{
	"docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	"xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	"pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
}

func item(f *drive.File, parent string) backup.Item {
	i := backup.Item{ID: f.Id, Parent: parent, Name: f.Name, MIME: f.MimeType, Revision: f.Version, Modified: f.ModifiedTime, Size: f.Size, MD5: f.Md5Checksum, SHA256: f.Sha256Checksum, Restricted: f.Capabilities == nil || !f.Capabilities.CanDownload}
	switch f.MimeType {
	case "application/vnd.google-apps.folder":
		i.Kind = "folder"
	case "application/vnd.google-apps.shortcut":
		i.Kind = "shortcut"
		if f.ShortcutDetails != nil {
			i.Target = f.ShortcutDetails.TargetId
		}
	case "application/vnd.google-apps.document":
		i.Kind = "docx"
	case "application/vnd.google-apps.spreadsheet":
		i.Kind = "xlsx"
	case "application/vnd.google-apps.presentation":
		i.Kind = "pptx"
	default:
		if strings.HasPrefix(f.MimeType, "application/vnd.google-apps.") {
			i.Kind = "unsupported"
		} else {
			i.Kind = "binary"
		}
	}
	return i
}
func failure(err error) error {
	var g *googleapi.Error
	if errors.As(err, &g) {
		switch g.Code {
		case 401:
			return Revoked
		case 403:
			for _, detail := range g.Errors {
				switch detail.Reason {
				case "exportSizeLimitExceeded":
					return errors.New("Drive export exceeds 10 MB limit")
				case "rateLimitExceeded", "userRateLimitExceeded", "downloadQuotaExceeded":
					return errors.New("Drive quota exceeded")
				}
			}
			return errors.New("Drive access prohibited by permissions, policy or export limit")
		case 404:
			return errors.New("Drive item no longer accessible")
		}
		return fmt.Errorf("Drive HTTP %d", g.Code)
	}
	if errors.Is(err, Revoked) {
		return Revoked
	}
	return errors.New("Drive request failed; check network and API access")
}
func (d *Drive) Inventory(ctx context.Context) ([]backup.Item, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Minute)
	defer cancel()
	root, e := d.svc.Files.Get("root").Fields("id").Context(ctx).Do()
	if e != nil {
		return nil, failure(e)
	}
	if !valid.MatchString(root.Id) {
		return nil, denied
	}
	folders := []string{root.Id}
	seen := map[string]bool{root.Id: true}
	var all []backup.Item
	for len(folders) > 0 {
		parent := folders[0]
		folders = folders[1:]
		tokens := map[string]bool{}
		token := ""
		for {
			if tokens[token] {
				return nil, errors.New("Drive repeated page token")
			}
			tokens[token] = true
			page, e := d.svc.Files.List().Q("'" + parent + "' in parents and trashed = false").Spaces("drive").Corpora("user").PageSize(500).PageToken(token).Fields("incompleteSearch,nextPageToken,files(" + fields + ")").Context(ctx).Do()
			if e != nil {
				return nil, failure(e)
			}
			if page.IncompleteSearch {
				return nil, errors.New("Drive returned incomplete inventory")
			}
			for _, f := range page.Files {
				if !valid.MatchString(f.Id) || seen[f.Id] || len(f.Parents) != 1 || f.Parents[0] != parent || f.Trashed || f.DriveId != "" || f.Version <= 0 || f.Name == "" || f.MimeType == "" {
					return nil, errors.New("inconsistent My Drive inventory; retry when source is stable")
				}
				seen[f.Id] = true
				p := parent
				if p == root.Id {
					p = ""
				}
				i := item(f, p)
				if i.Kind == "folder" {
					folders = append(folders, f.Id)
				}
				all = append(all, i)
			}
			token = page.NextPageToken
			if token == "" {
				break
			}
		}
	}
	return all, nil
}
func (d *Drive) Open(ctx context.Context, i backup.Item) (io.ReadCloser, error) {
	var res *http.Response
	var e error
	if format := formats[i.Kind]; format != "" {
		res, e = d.svc.Files.Export(i.ID, format).Context(ctx).Download()
	} else {
		res, e = d.svc.Files.Get(i.ID).Context(ctx).Download()
	}
	if e != nil {
		return nil, failure(e)
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		return nil, errors.New("incomplete Drive response")
	}
	return res.Body, nil
}
