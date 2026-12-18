package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"ahasva/internal/auth"
	"ahasva/internal/backup"
	"ahasva/internal/image"
	"ahasva/internal/provision"
	"ahasva/internal/restore"
	"ahasva/internal/vault"
	"github.com/google/uuid"
)

const usage = `Ahasva | personal My Drive to Azure Blob
  ahasva setup [--profile NAME] [--device-code] [--cpu 0.5] [--timeout 21600]
  ahasva profiles list
  ahasva profiles recover --profile NAME [--device-code]
  ahasva status | logs | run | schedule | reconnect
  ahasva verify [--full]
  ahasva restore --destination PATH [--run UUID] [--id DRIVE_ID]
All cloud commands accept --profile NAME and --device-code.
Use status --history for retained runs, status --run UUID --items for file IDs.`
const instructions = `In Google Cloud Console, select or create a project and enable Google Drive API.
Configure Google Auth Platform branding and audience. Add your test user if needed.
Create a Desktop app OAuth client under Clients and download its JSON.
External Testing refresh tokens for Drive expire after seven days. For unattended use,
publish to Production. Personal use may qualify for a verification exception and
show an unverified-app warning. Distribution may require Google verification.
Keep this file private. Never paste tokens or credentials into chat.`

var input = bufio.NewReader(os.Stdin)
var invalid = errors.New("invalid or canceled input")
var partial = errors.New("coverage incomplete")

func ask(label string) string {
	fmt.Print(label + " ")
	line, e := input.ReadString('\n')
	if e != nil && len(line) == 0 {
		return ""
	}
	return strings.TrimSpace(line)
}
func confirm() bool { return ask("Type yes to confirm [no]") == "yes" }
func consent(ctx context.Context) (auth.Credentials, string, error) {
	fmt.Println("Google Drive read-only. External OAuth Testing tokens expire after seven days. Use Production for unattended operation.")
	path := strings.Trim(ask("Google Desktop OAuth JSON path (Enter for instructions)"), "\"'")
	if path == "" {
		fmt.Println(instructions)
		return auth.Credentials{}, "", invalid
	}
	c, email, e := auth.Login(ctx, path)
	if e == nil {
		fmt.Printf("Google Drive %q (read-only, refresh verified)\n", email)
	} else {
		fmt.Println(instructions)
	}
	return c, email, e
}
func pick(ps []provision.Profile, name string) (provision.Profile, error) {
	for _, p := range ps {
		if p.Name == name || name == "" && len(ps) == 1 {
			return p, nil
		}
	}
	return provision.Profile{}, fmt.Errorf("%w; use profiles list and --profile NAME, or setup first", invalid)
}

type flags struct {
	name, dir, id, run           string
	device, full, history, items bool
	cpu                          float64
	timeout                      int
}

func parse(args []string) (flags, error) {
	var f flags
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.StringVar(&f.name, "profile", "", "profile name")
	fs.BoolVar(&f.device, "device-code", false, "use Azure device code")
	switch args[0] {
	case "setup":
		fs.Float64Var(&f.cpu, "cpu", 0.5, "0.5, 1 or 2 vCPU")
		fs.IntVar(&f.timeout, "timeout", 21600, "replica seconds")
	case "restore":
		fs.StringVar(&f.dir, "destination", "", "restore directory")
		fs.StringVar(&f.id, "id", "", "Drive item ID")
		fs.StringVar(&f.run, "run", "", "backup run")
	case "status":
		fs.StringVar(&f.run, "run", "", "run")
		fs.BoolVar(&f.history, "history", false, "walk history")
		fs.BoolVar(&f.items, "items", false, "include names and IDs")
	case "verify":
		fs.BoolVar(&f.full, "full", false, "read stored content")
	case "schedule", "run", "reconnect", "logs", "recover":
	default:
		return f, invalid
	}
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 || f.name != "" && !provision.ValidName.MatchString(f.name) || f.run != "" && uuid.Validate(f.run) != nil || args[0] == "restore" && f.dir == "" || args[0] == "setup" && (f.timeout < 300 || f.timeout > 86400 || f.cpu != 0.5 && f.cpu != 1 && f.cpu != 2) {
		return f, invalid
	}
	return f, nil
}
func preview(p provision.Profile, img *image.Image) {
	fmt.Printf(`
Review deployment for profile %s
Google %q | personal My Drive, read-only
Azure %q (%s) | tenant %s | signed-in principal %s
Region %s | resource group %s
Hot LRS %s / backup | versioning and 90-day blob and container soft delete
Authenticated network endpoint, no anonymous or shared-key access. No automatic pruning.
Environment environment | job %s | UTC cron %s | %g vCPU, %g GiB, timeout %ds
Register Storage, ManagedIdentity, App, OperationalInsights and ContainerRegistry as needed.
Worker identity worker gets container read/write without delete and registry pull.
You get container read and registry push. Azure job secret stores the Google grant.
Private Basic registry %s | worker %s
Estimated USD example per month, before free grants or discounts, not a quote
100 GB Hot LRS at $0.02/GB ~ $2 plus retained versions, 10k writes ~ $0.05,
10k reads ~ $0.004, four 1-hour 0.5 vCPU runs ~ $0.22, Basic ACR ~ $5.
No Log Analytics ingestion configured. Job reports incur Blob storage and requests.
Actual usage, region rates, billing eligibility, taxes and network/restore fees unknown.
Setup may update this profile's existing job and Google grant and starts a billable run.
`, p.Name, p.Email, p.Sub.Name, p.Sub.ID, p.Sub.TenantID, p.Principal, p.Region, p.Group(), p.Account(), p.Job(), p.Cron, p.CPUs, p.CPUs*2, p.Timeout, p.Registry(), img.Digest)
}
func setup(ctx context.Context, root, dir string, ps []provision.Profile, f flags) (int, error) {
	var p provision.Profile
	if f.name != "" {
		p, _ = pick(ps, f.name)
	}
	c, email, e := consent(ctx)
	if e != nil {
		return 3, e
	}
	if p.ID != "" && p.Subject != c.Subject {
		return 3, errors.New("Google identity differs from selected profile")
	}
	session := uuid.NewString()
	a, e := provision.Open(ctx, filepath.Join(root, "azure", session))
	if e != nil {
		return 3, e
	}
	fmt.Println("Opening Azure login. Use --device-code if the browser is unavailable.")
	subs, e := a.Login(f.device, p.Sub.TenantID)
	if e != nil {
		return 3, e
	}
	for i, s := range subs {
		fmt.Printf("%d. %q (%s) tenant %s\n", i+1, s.Name, s.ID, s.TenantID)
	}
	choice := 1
	if len(subs) > 1 {
		choice, _ = strconv.Atoi(ask("Select subscription number"))
	}
	if choice < 1 || choice > len(subs) {
		return 2, invalid
	}
	sub := subs[choice-1]
	if e = a.Select(sub); e != nil {
		return 3, e
	}
	if e = a.Principal(); e != nil {
		return 3, e
	}
	for _, existing := range ps {
		if existing.Subject == c.Subject && existing.Sub.ID == sub.ID {
			if f.name != "" && existing.Name != f.name {
				return 2, fmt.Errorf("already configured; resume with setup --profile %s", existing.Name)
			}
			p = existing
		}
	}
	if p.Recovery {
		return 2, errors.New("recovery profiles are read-only; use the original profile for provisioning")
	}
	if p.ID != "" && (p.Sub.ID != sub.ID || p.Sub.TenantID != sub.TenantID || p.Principal != a.User) {
		return 3, errors.New("Azure identity or subscription differs from saved profile")
	}
	regions, e := a.Regions()
	if e != nil {
		return 5, e
	}
	if p.ID == "" {
		id := strings.ReplaceAll(uuid.NewString(), "-", "")[:20]
		name := f.name
		if name == "" {
			name = "drive-" + id[:8]
		}
		region := regions[0]
		if slices.Contains(regions, "westeurope") {
			region = "westeurope"
		}
		custom := ask("Azure region [" + region + "] or list")
		if custom == "list" {
			fmt.Println(strings.Join(regions, ", "))
			custom = ask("Region [" + region + "]")
		}
		if custom != "" {
			region = custom
		}
		p = provision.Profile{ID: id, Name: name, Email: email, Subject: c.Subject, Sub: sub, Principal: a.User, Region: region, Cron: "0 2 * * 0", CPUs: f.cpu, Timeout: f.timeout}
		fmt.Println("Weekly on Sunday at 02:00 UTC")
	} else {
		fmt.Println("Resuming saved profile", p.Name)
	}
	p.Session = session
	if !slices.Contains(regions, p.Region) || !p.Valid() {
		return 2, errors.New("invalid profile or unavailable region")
	}
	img, e := image.Build()
	if e != nil {
		return 5, e
	}
	if p.Image != "" && !strings.HasSuffix(p.Image, "@"+img.Digest) {
		return 5, errors.New("use the CLI build that created this profile to resume it")
	}
	preview(p, img)
	if !confirm() {
		return 2, invalid
	}
	if e = p.Save(dir); e != nil {
		return 5, e
	}
	if e = a.Deploy(&p, img, c, dir); e != nil {
		fmt.Printf("Resources in %s may incur charges including storage and ACR. Inspect Azure Activity Log. Resume with ahasva setup --profile %s\n", p.Group(), p.Name)
		return 5, e
	}
	fmt.Println("Deployment readback succeeded. Starting first cloud execution.")
	return start(ctx, a, p, "backup", false)
}
func start(ctx context.Context, a *provision.Azure, p provision.Profile, mode string, wait bool) (int, error) {
	x, e := a.Start(p, mode)
	if e != nil {
		return 6, e
	}
	fmt.Printf("Cloud job accepted. You can close the laptop.\nahasva status --profile %s\nahasva restore --profile %s --destination PATH\n", p.Name, p.Name)
	if !wait {
		return 0, nil
	}
	fmt.Println("Waiting to verify execution and manifest. Closing the terminal stops observation only.")
	state, e := a.Wait(p, x)
	if e != nil {
		return 6, e
	}
	fmt.Printf("Execution ended %q\n", state)
	v, e := vault.New(p.Account(), p.Subject, a)
	if e != nil {
		return 6, e
	}
	r, e := v.Report(ctx, x.Run)
	if e != nil {
		return 6, fmt.Errorf("cannot confirm committed worker result: %w", e)
	}
	show(r, false)
	if r.Status != "complete" || r.Mode != mode {
		return 4, partial
	}
	if state != "Succeeded" {
		return 6, errors.New("Azure did not confirm success")
	}
	return 0, nil
}
func show(r backup.Report, items bool) {
	fmt.Println(r.Summary())
	for _, item := range r.Entries {
		if items {
			fmt.Printf("ID %q parent %q name %q %q %q version %q SHA-256 %q\n", item.ID, item.Parent, item.Name, item.Outcome, item.Reason, item.Version, item.Digest)
		} else if item.Reason != "" {
			fmt.Printf("Item %q %q\n", item.ID, item.Reason)
		}
	}
}
func status(ctx context.Context, a *provision.Azure, v *vault.Vault, p provision.Profile, f flags, logs bool) (int, error) {
	var rows []provision.Execution
	if !p.Recovery {
		cron, e := a.Inspect(p)
		if e != nil {
			return 6, e
		}
		fmt.Printf("Profile %s | %q | %s | schedule %s UTC\n", p.Name, p.Email, p.Sub.ID, cron)
		rows, e = a.Executions(p)
		if e != nil {
			return 6, e
		}
		for i, x := range rows {
			if i >= 5 && !logs {
				break
			}
			fmt.Printf("%s %q %q run %q\n", x.Started.Format(time.RFC3339), x.Name, x.State, x.Run)
		}
	} else {
		fmt.Println("Recovery profile. Showing Blob records only.")
	}
	idx, e := v.Index(ctx)
	if e != nil {
		return 6, fmt.Errorf("no readable worker index yet: %w", e)
	}
	if logs {
		event, err := v.Log(ctx)
		if err != nil {
			return 6, err
		}
		fmt.Printf("Azure worker log %s | %s %s | processed %d/%d, copied %d bytes\n", event.At.Format(time.RFC3339), event.Run, event.Phase, event.Processed, event.Total, event.Bytes)
		if idx.Last == "" {
			return 0, nil
		}
	}
	fmt.Printf("Last complete backup %s | latest backup %s | latest verification %s\n", idx.Complete, idx.Backup, idx.Verification)
	run := idx.Last
	if f.run != "" {
		run = f.run
	}
	if run == "" {
		return 6, errors.New("no committed worker result yet")
	}
	seen := map[string]bool{}
	code := 0
	for run != "" {
		if seen[run] {
			return 6, vault.Invalid
		}
		seen[run] = true
		r, e := v.Report(ctx, run)
		if e != nil {
			return 6, e
		}
		show(r, f.items)
		if len(seen) == 1 && r.Status != "complete" {
			code = 4
		}
		if !f.history && (!logs || len(seen) >= 10) {
			break
		}
		run = r.Previous
	}
	if idx.Verification != "" && !seen[idx.Verification] && f.run == "" {
		r, err := v.Report(ctx, idx.Verification)
		if err != nil {
			return 6, err
		}
		show(r, false)
		if r.Base == idx.Backup && r.Status != "complete" {
			code = 4
		}
	}
	if code == 4 {
		return 4, partial
	}
	if len(rows) > 0 && !rows[0].Active() && rows[0].State != "Succeeded" && f.run == "" {
		return 6, errors.New("latest Azure execution unsuccessful")
	}
	return 0, nil
}
func recoverProfile(ctx context.Context, root, dir string, ps []provision.Profile, f flags) (int, error) {
	if f.name == "" {
		return 2, invalid
	}
	if _, e := pick(ps, f.name); e == nil {
		return 2, errors.New("profile already exists")
	}
	p := provision.Profile{Name: f.name, Session: uuid.NewString()}
	group := ask("Original Azure resource group name (ahasva-...)")
	a, e := provision.Open(ctx, filepath.Join(root, "azure", p.Session))
	if e != nil {
		return 3, e
	}
	subs, e := a.Login(f.device, "")
	if e != nil {
		return 3, e
	}
	for i, s := range subs {
		fmt.Printf("%d. %q (%s) tenant %s\n", i+1, s.Name, s.ID, s.TenantID)
	}
	n, e := strconv.Atoi(ask("Select subscription number"))
	if e != nil || n < 1 || n > len(subs) {
		return 2, invalid
	}
	if e = a.Select(subs[n-1]); e != nil {
		return 3, e
	}
	if e = a.Recover(&p, group); e != nil {
		return 6, e
	}
	p.Subject, e = vault.RecoverSubject(ctx, p.Account(), a)
	if e != nil {
		return 6, e
	}
	fmt.Println("Save read-only recovery profile", p.Name, "for", p.Account(), "in subscription", p.Sub.ID)
	if !confirm() {
		return 2, invalid
	}
	if e = p.Save(dir); e != nil {
		return 6, e
	}
	return 0, nil
}
func command(ctx context.Context, args []string) (int, error) {
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" {
		fmt.Println(usage)
		return 0, nil
	}
	root, e := os.UserConfigDir()
	if e != nil {
		return 6, e
	}
	root = filepath.Join(root, "ahasva")
	dir := filepath.Join(root, "profiles")
	ps, e := provision.Profiles(dir)
	if e != nil {
		return 6, e
	}
	if slices.Equal(args, []string{"profiles", "list"}) {
		for _, p := range ps {
			fmt.Printf("%s %q %q %s %s\n", p.Name, p.Email, p.Sub.Name, p.Sub.ID, p.Group())
		}
		if len(ps) == 0 {
			fmt.Println("No saved profiles. Run ahasva setup.")
		}
		return 0, nil
	}
	if len(args) >= 2 && args[0] == "profiles" && args[1] == "recover" {
		args = args[1:]
	}
	f, e := parse(args)
	if e != nil {
		fmt.Println(usage)
		return 2, e
	}
	if args[0] == "recover" {
		return recoverProfile(ctx, root, dir, ps, f)
	}
	if args[0] == "setup" {
		return setup(ctx, root, dir, ps, f)
	}
	p, e := pick(ps, f.name)
	if e != nil {
		return 2, e
	}
	if p.Recovery && args[0] != "status" && args[0] != "logs" && args[0] != "restore" {
		return 2, errors.New("recovery profile permits status, logs and restore only")
	}
	a, e := provision.Open(ctx, filepath.Join(root, "azure", p.Session))
	if e != nil {
		return 3, e
	}
	if f.device || a.Select(p.Sub) != nil {
		if _, e = a.Login(f.device, p.Sub.TenantID); e != nil {
			return 3, e
		}
		if e = a.Select(p.Sub); e != nil {
			return 3, e
		}
	}
	v, e := vault.New(p.Account(), p.Subject, a)
	if e != nil {
		return 6, e
	}
	switch args[0] {
	case "status", "logs":
		return status(ctx, a, v, p, f, args[0] == "logs")
	case "run":
		return start(ctx, a, p, "backup", false)
	case "verify":
		mode := "verify"
		if f.full {
			mode = "full"
		}
		return start(ctx, a, p, mode, true)
	case "restore":
		if f.run == "" {
			idx, err := v.Index(ctx)
			if err != nil {
				return 6, err
			}
			f.run = idx.Complete
		}
		if f.run == "" {
			return 4, errors.New("no complete backup available; select a verified item from a partial run explicitly")
		}
		r, e := v.Report(ctx, f.run)
		if e != nil {
			return 6, e
		}
		fmt.Println("Restoring backup", r.Run)
		out, e := restore.Restore(ctx, v, r, f.id, f.dir)
		if out != "" {
			fmt.Printf("Destination %q\n", out)
		}
		if e != nil {
			return 6, e
		}
		return 0, nil
	case "schedule", "reconnect":
		p.Cron, e = a.Inspect(p)
		if e != nil {
			return 6, e
		}
		var c *auth.Credentials
		if args[0] == "schedule" {
			fmt.Println("Current UTC schedule", p.Cron)
			cadence := ask("Choose daily, weekly (Sunday) or monthly (first day), at 02:00 UTC")
			p.Cron = map[string]string{"daily": "0 2 * * *", "weekly": "0 2 * * 0", "monthly": "0 2 1 * *"}[cadence]
			if p.Cron == "" {
				return 2, invalid
			}
			fmt.Printf("Change %s to %s at 02:00 UTC (%s)\n", p.Name, cadence, p.Cron)
		} else {
			g, _, err := consent(ctx)
			if err != nil {
				return 3, err
			}
			if g.Subject != p.Subject {
				return 3, errors.New("different Google identity; reconnect canceled")
			}
			c = &g
			fmt.Println("Replace Google job secret and start a backup for", p.Name)
		}
		if !confirm() {
			return 2, invalid
		}
		if e = a.Change(p, c); e != nil {
			return 5, e
		}
		if e = p.Save(dir); e != nil {
			return 6, e
		}
		if c != nil {
			return start(ctx, a, p, "backup", true)
		}
		fmt.Println("Schedule read back from Azure", p.Cron, "UTC")
		return 0, nil
	}
	return 2, invalid
}
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code, e := command(ctx, os.Args[1:])
	stop()
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		if errors.Is(e, provision.LoginError) {
			code = 3
		} else if errors.Is(e, invalid) {
			code = 2
		} else if code == 0 {
			code = 6
		}
	}
	os.Exit(code)
}
