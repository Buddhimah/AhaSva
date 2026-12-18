package provision

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/google/uuid"
)

const install = "install Microsoft Azure CLI with winget install --exact --id Microsoft.AzureCLI and reopen your terminal, or see https://aka.ms/installazurecli"

var LoginError = errors.New("Azure sign-in failed; check MFA, tenant policy and active subscription, or retry with --device-code")

type Subscription struct{ ID, TenantID, Name, State, EnvironmentName, CloudName string }

func (s Subscription) public() bool {
	return s.EnvironmentName == "AzureCloud" || s.EnvironmentName == "" && s.CloudName == "AzureCloud"
}

type Azure struct {
	ctx      context.Context
	exe, dir string
	args     []string
	Sub      Subscription
	User     string
	mu       sync.Mutex
	tokens   map[string]azcore.AccessToken
}

func Open(ctx context.Context, dir string) (*Azure, error) {
	path, e := exec.LookPath("az")
	if e != nil || !filepath.IsAbs(path) {
		return nil, errors.New(install)
	}
	path, e = filepath.EvalSymlinks(path)
	if e != nil {
		return nil, errors.New(install)
	}
	a := &Azure{ctx: ctx, dir: dir, exe: path, tokens: map[string]azcore.AccessToken{}}
	if runtime.GOOS == "windows" {
		trusted := false
		for _, base := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramW6432")} {
			if base != "" && strings.EqualFold(path, filepath.Join(base, "Microsoft SDKs", "Azure", "CLI2", "wbin", "az.cmd")) {
				trusted = true
			}
		}
		if !trusted {
			return nil, errors.New("expected Azure CLI from the official Windows MSI; " + install)
		}
		a.exe = filepath.Join(filepath.Dir(path), "..", "python.exe")
		a.args = []string{"-IBm", "azure.cli"}
	}
	st, e := os.Stat(a.exe)
	if e != nil || !st.Mode().IsRegular() || runtime.GOOS != "windows" && st.Mode().Perm()&0022 != 0 {
		return nil, errors.New(install)
	}
	if e = os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	var v map[string]any
	if a.az(ctx, &v, "version") != nil || v["azure-cli"] == nil {
		return nil, errors.New(install)
	}
	return a, nil
}
func (a *Azure) az(ctx context.Context, out any, args ...string) error {
	login := args[0] == "login"
	limit := 2 * time.Minute
	if login {
		limit = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, a.exe, append(append(append([]string{}, a.args...), args...), "--output", "json")...)
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(strings.ToUpper(kv), "=")
		if !strings.HasPrefix(key, "AZURE_") && !strings.HasPrefix(key, "ARM_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, "AZURE_CONFIG_DIR="+a.dir, "AZURE_CORE_COLLECT_TELEMETRY=no", "AZURE_CORE_LOGIN_EXPERIENCE_V2=off", "AZURE_CORE_ENABLE_BROKER_ON_WINDOWS=false", "AZURE_EXTENSION_USE_DYNAMIC_INSTALL=no", "AZURE_LOGGING_ENABLE_LOG_FILE=false")
	if login {
		cmd.Stderr = os.Stderr
	}
	data, err := cmd.Output()
	if err != nil || out != nil && json.Unmarshal(data, out) != nil {
		return LoginError
	}
	return nil
}
func (a *Azure) Login(device bool, tenant string) ([]Subscription, error) {
	args := []string{"login"}
	if device {
		args = append(args, "--use-device-code")
	}
	if tenant != "" {
		if uuid.Validate(tenant) != nil {
			return nil, LoginError
		}
		args = append(args, "--tenant", tenant)
	}
	var subs []Subscription
	if err := a.az(a.ctx, &subs, args...); err != nil {
		return nil, err
	}
	var enabled []Subscription
	for _, s := range subs {
		if s.State == "Enabled" && s.public() && uuid.Validate(s.ID) == nil && uuid.Validate(s.TenantID) == nil {
			enabled = append(enabled, s)
		}
	}
	if len(enabled) == 0 {
		return nil, errors.New("no active public Azure subscription; activate billing and verify access")
	}
	return enabled, nil
}
func (a *Azure) Select(s Subscription) error {
	if uuid.Validate(s.ID) != nil || uuid.Validate(s.TenantID) != nil {
		return LoginError
	}
	var actual Subscription
	if a.az(a.ctx, &actual, "account", "show", "--subscription", s.ID) != nil || actual.ID != s.ID || actual.TenantID != s.TenantID || actual.State != "Enabled" || !actual.public() {
		return LoginError
	}
	a.Sub = actual
	return nil
}
func (a *Azure) Principal() error {
	if a.az(a.ctx, nil, "account", "set", "--subscription", a.Sub.ID) != nil || a.az(a.ctx, &a.User, "ad", "signed-in-user", "show", "--query", "id") != nil || uuid.Validate(a.User) != nil {
		return errors.New("cannot identify signed-in Azure user; allow Microsoft Graph User.Read")
	}
	return nil
}
func (a *Azure) GetToken(ctx context.Context, opts policy.TokenRequestOptions) (azcore.AccessToken, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var zero azcore.AccessToken
	if len(opts.Scopes) != 1 {
		return zero, LoginError
	}
	aud := strings.TrimSuffix(opts.Scopes[0], ".default")
	if aud != "https://storage.azure.com/" && aud != "https://management.azure.com/" {
		return zero, LoginError
	}
	if t := a.tokens[aud]; time.Until(t.ExpiresOn) > 3*time.Minute {
		return t, nil
	}
	var t struct {
		AccessToken, Tenant, Subscription string
		Exp                               int64 `json:"expires_on"`
	}
	if a.az(ctx, &t, "account", "get-access-token", "--resource", aud, "--subscription", a.Sub.ID) != nil || t.Tenant != a.Sub.TenantID || t.Subscription != a.Sub.ID || t.AccessToken == "" || t.Exp <= time.Now().Unix() {
		return zero, LoginError
	}
	token := azcore.AccessToken{Token: t.AccessToken, ExpiresOn: time.Unix(t.Exp, 0)}
	a.tokens[aud] = token
	return token, nil
}

type object = map[string]any

func obj(v any) object        { x, _ := v.(object); return x }
func str(v any) string        { s, _ := v.(string); return s }
func array(v any) []any       { x, _ := v.([]any); return x }
func props(v object) object   { return obj(v["properties"]) }
func (a *Azure) base() string { return "/subscriptions/" + a.Sub.ID }

var absent = errors.New("Azure resource not found")
var safeCode = regexp.MustCompile("^[A-Za-z0-9._-]{1,90}$")

func (a *Azure) wait(d time.Duration) error {
	select {
	case <-a.ctx.Done():
		return a.ctx.Err()
	case <-time.After(d):
		return nil
	}
}
func (a *Azure) arm(method, path, api string, body any) (object, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	if body == nil {
		b = nil
	}
	endpoint := "https://management.azure.com" + path + "?api-version=" + api
	starting := method == "POST" && strings.HasSuffix(path, "/start")
	client := http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for n := 0; ; n++ {
		t, e := a.GetToken(a.ctx, policy.TokenRequestOptions{Scopes: []string{"https://management.azure.com/.default"}})
		if e != nil {
			return nil, e
		}
		req, e := http.NewRequestWithContext(a.ctx, method, endpoint, bytes.NewReader(b))
		if e != nil {
			return nil, errors.New("invalid ARM resource path")
		}
		req.Header.Set("Authorization", "Bearer "+t.Token)
		req.Header.Set("Content-Type", "application/json")
		res, e := client.Do(req)
		if e != nil {
			return nil, fmt.Errorf("Azure network request failed for %s; check status before retrying", path)
		}
		data, e := io.ReadAll(io.LimitReader(res.Body, 16<<20))
		res.Body.Close()
		if e != nil {
			return nil, errors.New("failed to read Azure response")
		}
		var result object
		decode := json.Unmarshal(data, &result)
		if res.StatusCode >= 200 && res.StatusCode < 300 {
			// Job start may return an operation URL rather than an execution body.
			// Never send the bearer token to another host or repeat the POST.
			if starting && res.StatusCode == http.StatusAccepted {
				location := res.Header.Get("Location")
				if location == "" && method == "POST" {
					return object{}, nil
				}
				if location != "" {
					next, err := url.Parse(location)
					if err != nil || next.User != nil || next.Scheme != "https" || !strings.EqualFold(next.Host, "management.azure.com") || !strings.HasPrefix(strings.ToLower(next.Path), strings.ToLower(a.base())+"/") {
						return nil, errors.New("unexpected Azure operation URL; check status")
					}
					endpoint = next.String()
				}
				if n >= 60 {
					return nil, errors.New("job start observation timed out; use status before retrying")
				}
				method = "GET"
				b = nil
				delay := 3 * time.Second
				if d, err := time.ParseDuration(res.Header.Get("Retry-After") + "s"); err == nil {
					delay = max(delay, d)
				}
				if err := a.wait(delay); err != nil {
					return nil, err
				}
				continue
			}
			if len(bytes.TrimSpace(data)) == 0 {
				return object{}, nil
			}
			if decode != nil {
				return nil, errors.New("expected Azure JSON response")
			}
			return result, nil
		}
		if res.StatusCode == 404 {
			return nil, absent
		}
		if method == "GET" && n < 5 && (res.StatusCode == 429 || res.StatusCode >= 500) {
			delay := time.Second << n
			if d, e := time.ParseDuration(res.Header.Get("Retry-After") + "s"); e == nil {
				delay = max(delay, d)
			}
			if e = a.wait(delay); e != nil {
				return nil, e
			}
			continue
		}
		code := str(obj(result["error"])["code"])
		if !safeCode.MatchString(code) {
			code = "request rejected"
		}
		return nil, fmt.Errorf("Azure %s %s returned HTTP %d (%s); check permissions, quota, billing and policy", method, path, res.StatusCode, code)
	}
}
func (a *Azure) get(path, api string) (object, error) { return a.arm("GET", path, api, nil) }
func (a *Azure) poll(path, api string, ready func(object) bool) (object, error) {
	for i := 0; i < 180; i++ {
		v, err := a.get(path, api)
		if err != nil && !errors.Is(err, absent) {
			return nil, err
		}
		state := str(props(v)["provisioningState"])
		if strings.EqualFold(state, "failed") || strings.EqualFold(state, "canceled") {
			return nil, fmt.Errorf("Azure provisioning failed for %s; inspect Activity Log", path)
		}
		if err == nil && (state == "" || strings.EqualFold(state, "Succeeded")) && ready(v) {
			return v, nil
		}
		if err = a.wait(5 * time.Second); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("timed out waiting for Azure readback of %s", path)
}
