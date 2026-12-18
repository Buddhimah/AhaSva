# Ahasva — production CLI implementation contract

**Instructions for Codex:** Put this file at the repository root as `AGENTS.md`. This replaces all prior UI, design, demo and implementation specifications where they conflict. The product name is provisional. The output must be executable software, not a plan, mock dashboard, simulated transfer, or screenshots. Start by inspecting the existing repository. Reuse working backend code; remove or isolate demo-only code and unnecessary frontend dependencies without discarding unrelated user work.

## 1. Definition of the product

A self-hosted-in-the-user's-Azure-subscription, one-way, scheduled Google Drive backup to Azure Blob Storage. A user runs a small CLI once on their laptop, authorizes Google and Azure, reviews the deployment, and leaves. The backup continues in Azure even if the laptop is off. No vendor-operated server, telemetry, mandatory Ahasva account or third-party access to tokens or content.

This project is based on a real deployment already used by the author: Google OAuth `drive.readonly`, Azure Container Apps scheduled jobs, Azure user-assigned managed identity, private Blob container, Blob versioning and 90-day soft deletion. The prior deployment used `rclone copy`. Preserve these safety properties. The goal is to automate the deployment and verify the backup, not merely show the user the commands.

**Initial supported scope:** personal Google My Drive and a user-controlled active Azure subscription. Existing files, subfolders, binary documents, photos, large files, empty folders as metadata, supported Google Docs/Sheets/Slides exports and duplicate names. Shared Drives, Gmail, Google Photos, full native Google document revision history and permissions restoration are explicitly outside v1. Do not silently include or claim to protect them. Files whose provider or file format prevents downloading/exporting must be reported individually and make coverage incomplete. Never claim a complete backup when any supported item is missing.

## 2. Required real user journey

Target Windows 11 first; keep the Go CLI portable to Linux and macOS. No GUI or web server beyond a temporary loopback OAuth callback for Google's sign-in.

The normal command is:

    ahasva setup

1. Ask for the path to the downloaded Google **Desktop app** OAuth credentials JSON (or allow drag-and-drop into terminal). This is one input, not two pasted secrets. If missing, print short, accurate Google Cloud Console steps: create/select project, enable Drive API, configure OAuth audience and branding as applicable, create Desktop OAuth client, download JSON. Explain the testing-mode refresh-token lifetime trap and the applicable Google personal-use/publishing requirements. Never request Drive write access.
2. Launch the real Google browser consent flow, request offline access, verify read-only scope and refresh capability, and display the authenticated Drive identity. Do not accept a demo token.
3. Detect Azure CLI. If absent, offer a clearly disclosed official installation path (or exact install command), verifying the executable before use. Launch real `az login`; provide device-code fallback where supported. Use isolated Azure CLI configuration, not an arbitrary already-active corporate subscription. Show tenant and subscription and ask the user to select when there are multiple. A Microsoft app registration/client secret is not required for this interactive flow.
4. Choose sensible defaults: subscription user's selection; supported region suggested from available locations (user can override); Hot LRS storage; weekly backup on Sunday at 02:00 UTC; 90-day blob and container soft deletion; versioning enabled. Advanced options are optional, not mandatory.
5. Present a single actual deployment preview: Google identity, Azure tenant/subscription, region, planned resource names, schedule/timezone, permission boundaries, estimated storage/transaction/compute/logging costs and any additional registry cost. Clearly label estimates and unknowns. Obtain confirmation before billable Azure resource creation, role assignment or changing cloud configuration.
6. Provision all dependencies for real; show concise step-by-step progress. Start the initial cloud execution. Wait for Azure to confirm it was created and report its execution ID and observed state. Do not show "Backup completed" until the execution and verification result actually prove completion.
7. Say that the terminal/laptop may be closed once the job is accepted and provisioned, and give the commands to check progress and perform a restore.

Ordinary users must not manually create a storage account, resource group, managed identity, role assignment, secrets, Container Apps environment, job, or cron syntax. They must not leave the machine running during cloud transfers. If provider authorization or billing is not available, stop with the precise required action; no bypass of MFA or account consent.

Typical successful setup output (illustrative format only; real values must be fetched):

    Google Drive: <actual account> (read-only)
    Azure:        <actual subscription>
    Schedule:     Sundays at 02:00 UTC
    ...
    Deployment:   Succeeded
    First run:    Running
    Execution:    <actual ID>
    Next:         ahasva status

## 3. Implementation architecture and non-negotiable boundaries

Use Go, a CLI (standard flags or Cobra), official maintained Google Drive and Azure SDKs, Azure CLI for provisioning/authenticated ARM operations, and a Linux container for the actual worker. Keep the executable/configuration small. No React, Wails, Electron, demo mode, mock API in production, fake progress, hardcoded account IDs, manual scripted substitutions, or persistent dependency on the user's laptop.

Components:
- `cmd/ahasva`: local CLI, account authentication, deployment, status, verify, restore, reconnect.
- `cmd/worker`: cloud backup process (can share modules with CLI).
- `internal/googleauth`, `internal/provision`, `internal/backup`, `internal/manifest`, `internal/restore`: real adapters and testable domain logic; adapt existing repo structure if sound.
- Dockerfile, pinned Go module dependencies, infrastructure definitions/templates, automated tests, release workflow, concise README, security and recovery guidance, license and third-party notices.

**Transfer-engine decision:** The working original deployment used rclone. It is acceptable to reuse its verified non-destructive copy behavior and pin its exact release/digest, but a path-based copy alone is insufficient to guarantee coverage because Google Drive permits duplicate names and may have native-document export collisions. Prefer an ID-based worker using the official Drive and Blob SDKs if the existing rclone backend cannot safely handle these cases. There must be one implemented production transfer path, not two unfinished alternatives. Backup records must identify Drive file IDs independently of names, and preserve enough metadata to recover a folder tree. Never use `rclone sync`, `move`, `purge`, or any Drive mutation. Do not mark an ordinary rclone exit code as proof of full coverage.

Data path: Google Drive API → Azure worker → user-owned Blob container; the laptop only provisions, authenticates and retrieves explicitly requested restoration data. Stream large files with bounded memory and resumable/retriable Azure block uploads; avoid staging the whole Drive to local disk or container disk.

## 4. Real provisioning (the most important implementation work)

Use supported, pinned Azure API versions/CLI operations tested with the actual deployment. Do not generate imaginary APIs; check official docs and actual command output. Use safe argument vectors rather than shell interpolation, handle Windows executable resolution and quoting. Check subprocess exit codes, parse structured JSON, set bounded timeouts, redact secrets and fail clearly.

Automatically do all of the following after confirmation:

1. Verify correct subscription/tenant, subscription state, user permissions, billing and selected region/service availability as far as provider APIs allow. Explicitly identify missing permissions for resource creation and role assignments; registering providers may require extra privileges.
2. Register required providers (Microsoft.Storage, Microsoft.ManagedIdentity, Microsoft.App, Microsoft.OperationalInsights; registry provider when needed) and wait for registration.
3. Create a dedicated tagged resource group and globally unique valid storage account name, GPv2/LRS, HTTPS-only/TLS 1.2+, HNS disabled for versioning compatibility, anonymous blob access disabled, shared-key authorization disabled, and private container. The Azure storage network endpoint may remain reachable for authenticated Container Apps traffic; explain that this is not anonymous public access. Do not silently grant networking exceptions.
4. Enable blob versioning, blob soft deletion and container soft deletion (90 days); verify the resulting settings through Azure. No automatic data deletion/lifecycle expiration by default. A versioning retention policy is a separately approved cost/retention choice.
5. Create a dedicated user-assigned managed identity. Give it data permissions only on its backup container, preferably a tested custom role that allows needed read/write operations but not deletion. If a custom role cannot be used, explicitly disclose and obtain consent for container-scoped Storage Blob Data Contributor (which permits deletion) before using it. Never grant the worker Contributor on the subscription or use account keys/SAS as a shortcut. Provide explicitly authorized human data-plane read access for restore/verification where needed.
6. Create the Azure Container Apps environment and scheduled Job, consumption configuration (initial 0.5 CPU/1 GiB, configurable), schedule in UTC, replica count 1, bounded retries and sufficient validated execution timeout (start with 21600 seconds if supported, then allow adjustment). Use a per-profile lease/lock or equivalent tested mechanism to avoid overlapping worker writes between scheduled and manual runs. Handle lock recovery on crashes.
7. Worker image must exist and be pullable: use a verified pinned digest of the maintained release image; document reproducible build and image provenance. For development or pre-release testing without a published image, provide an actual automated image build/push route to user-owned ACR, with registry resource/cost explicitly included in the plan and an appropriately scoped pull identity. Test that route; do not reference an imaginary public image or tag. Do not claim a downloadable release exists until it has actually been built and published.
8. Pass the Google OAuth config and refresh token via Container Apps secret references or an implemented secure Key Vault mechanism. Inject the Azure account/container and managed identity client ID as non-secret configuration. Never put secrets into CLI arguments, printed commands, logs, manifests, diagnostics, Git, screenshots, telemetry, or resource tags. Prefer direct secure API requests. If an ARM JSON temp file is unavoidable, create with owner-only permissions (including Windows ACL), never print it and securely remove it in finally/defer. Do not dump job secrets when querying status. Do not retain local Google tokens after setup unless explicitly opted in using OS-backed secure storage. Validate refresh using the same actual Google client.
9. Read back deployed state, verify identity binding, private container, security settings and schedule, handle RBAC propagation with bounded retries, then actually start the job and obtain its execution ID. Show clear recovery instructions if a partially failed installation remains.

The CLI must work for different Google accounts and Azure subscriptions, not only the author's environment. Each installation gets a unique profile and stable owned resource IDs/tags; preserve a nonsecret local profile record. Never silently adopt or overwrite pre-existing unowned resources. Re-running setup for the same profile must safely resume/reconcile interrupted provisioning and avoid duplicate charges. A second account pair must get its own independent deployment; don't overwrite first profile tokens. No destructive rollback by default. Show recovery commands and any resources incurring charges on failure.

## 5. Backup correctness, security and recovery

- Request only `https://www.googleapis.com/auth/drive.readonly` for Drive. Use a genuine desktop loopback OAuth flow with random state, PKCE where supported, offline access and validated granted scopes. Reject broader Drive write scopes. Verify authorized user and refresh ability; distinguish expired/revoked access, OAuth testing-mode limitations and provider policy restrictions. `reconnect` replaces that profile's Google secret safely after explicit confirmation; verify subsequent execution.
- Preserve files removed from source in destination, retain previous changed content via versioning, never prune data automatically. Track file ID, parent/path, name, MIME type, source version/modified time, size, source checksum where provided, destination blob key/version ID, computed digest, outcome and timestamps. Path collisions, duplicate names, folders, shortcuts (document explicit behavior), export extensions, invalid local filenames and Unicode must be handled without silent overwrites.
- Use paginated inventory and bounded concurrency; compare source changes and the durable manifest to skip unchanged verified content. Retry transient errors (429, 5xx, network faults) with exponential backoff and jitter; respect quotas and Retry-After. Permanent errors and unavailable exports are visible, with nonzero/partial outcome. Handle crash/resume without a corrupt blob being mistaken for a good backup.
- Google-native docs: implement supported exports (DOCX/XLSX/PPTX), retain metadata and explicitly report unsupported formats, download restrictions and export size limits. No promise of native edit history, permissions, or perfect fidelity.
- Commit a run manifest only when its records are durable. Record each failure plus missing, changed-during-run, skipped unchanged, copied, verified and retained/deleted-at-source counts. Detect source changes during transfer using source revision/metadata; retry or disclose as incomplete. A run must not claim a consistent point-in-time snapshot if Drive changes while listing.
- Verify actual blob presence, expected byte length and checksums where applicable. A full content verification mode must read the stored bytes, compute their digests, and compare with recorded/source digests; manifest-only comparison is not full content verification. Record the last verification and actual result. Produce a complete/partial/failed status that cannot go green with missing supported items.
- Restoration must work using Azure authorization even when Google is unavailable. Restore selected files, folder trees or a full backup from a selected retained manifest/version. Validate bytes after restoring; use safe destination paths, avoid traversal and Windows reserved-name collisions, preserve a mapping of disambiguated names, and never overwrite local files without explicit consent.
- Logs: useful progress/bytes/files and actionable failure reason; no secrets or full document contents. Minimize filename logging in normal operation. Explain data access/trust boundaries: Google and Azure are the user's providers; read-only prevents source modification but not misuse of a leaked token to read data. Protect Azure MFA, job secret access and admin privileges. Blob soft delete/versioning is not immutable ransomware protection or protection against every privileged Azure administrator.
- No deletion, purge, forced teardown or shared-key fallback exposed as normal commands. Do not modify the source Drive even in integration tests; test data preparation creates fixtures with separate, user-authorized tooling.

## 6. Required commands (implement these, not placeholders)

| Command | Real behavior |
|---|---|
| `ahasva setup` | Authenticate and provision, start first job; supports interactive resume. |
| `ahasva profiles list` | List actual saved profiles; select one with explicit `--profile` when needed. |
| `ahasva status [--profile NAME]` | Query real Azure job executions and saved backup/verification manifests; show last success, failure details and schedule. |
| `ahasva run [--profile NAME]` | Start an actual job, return execution ID; reject overlapping runs safely. |
| `ahasva logs [--profile NAME]` | Retrieve actual Azure logs with secret-safe handling and documented availability. |
| `ahasva verify [--profile NAME] [--full]` | Compare inventory/manifest/Blob state, and optionally read stored content for verification. Distinguish stale/source changes from missing data. |
| `ahasva restore [--profile NAME] --destination PATH` | Permit safe selection of retained run/version and single file/folder/all; restore real bytes and verify. |
| `ahasva reconnect [--profile NAME]` | Reauthorize Google read-only and replace correct secret. |
| `ahasva schedule [--profile NAME]` | Change real job schedule with daily/weekly/monthly choices, display UTC and confirm. |

Use documented exit codes (0 only for requested successful operation, distinguish partial, auth, invalid inputs, deployment and runtime failures). Treat invocation of successful job start as acceptance, not finished backup. Provide actionable errors; never suppress failure to make the output look nice.

## 7. Mandatory implementation and release gates

Do the work in this order; do not stop after the first milestone or return a design-only answer.

A. Audit the existing repo. Identify fake handlers, mock state, no-op buttons and hardcoded responses. Replace or remove them. Build a running CLI and worker. Prove real Google read-only auth, actual Azure login, resource creation and verified image pull on an authorized test subscription.

B. Complete the end-to-end backup, manifests, verification and restore. Test the CLI's happy path and failure paths locally, including unit tests with fake dependencies **only in tests**, and build actual Windows executable and Linux worker image. No runtime demo flag or simulated cloud operations.

C. With explicit user permission and test accounts, execute **real** acceptance tests. If real accounts/secrets/cloud permissions are unavailable to Codex, mark the gate BLOCKED, tell the user exactly which command to run to authenticate, and continue the live validation when they return the output. Do not request secret values in chat or commit them. No fake evidence.

Live acceptance checklist:
- [ ] Fresh Google account A and Azure subscription A setup using only OAuth JSON, actual browser consent and normal confirmation/selection prompts.
- [ ] Fixture includes nested directories, larger binary, small files, Unicode, duplicate names, supported native Google exports; verify all supported content with source inventory by ID.
- [ ] First Azure job completes, manifest and checksums match. Recover data through the real CLI and byte-compare it to fixtures.
- [ ] Modify and add test files via separate authorized fixture tooling; rerun. Unchanged bytes are not reuploaded unnecessarily; changes and prior content are recoverable.
- [ ] Remove a fixture via Google UI/fixture tooling only; backup retains it.
- [ ] Interrupt provisioning and worker transfer; rerun/resume, no duplicate installations or loss. Test overlapping runs, RBAC propagation, revoked auth, wrong credentials and quota/network failures.
- [ ] Verify actual scheduled execution without laptop involvement; demonstrate token refresh after access token expiry and monitor beyond the OAuth testing-mode failure window before asserting long-term unattended operation.
- [ ] Check Azure anonymous access fails, storage settings and scoped identity are correct, read-only OAuth is verified and logs/artifacts contain no credentials.
- [ ] In a genuinely separate Google account B and Azure subscription B, install on a fresh machine/profile and repeat upload/verification/restore. Prove account separation and correct subscription selection.

D. Finish release packaging: reproducible build instructions, pinned worker image digest, checksums for Windows binary and container, published image or fully functional authorized ACR build path, clean README quick start and troubleshooting, license, CI. Include recovery instructions when local profile is lost. No claim of production readiness while any required live acceptance test is blocked or failed. A local unit test or compilation success is not a substitute for real transfer evidence.

Report actual observed results with sanitized command outputs, exit codes, tests, observed Azure execution status, verification and restored file digest matches. Identify remaining limitations explicitly. Do not fabricate output, use unapproved paid resources, or call the product complete based on UI appearance.

## 8. Official references to verify during implementation

- Google OAuth native apps: https://developers.google.com/identity/protocols/oauth2/native-app
- Google OAuth token expiration: https://developers.google.com/identity/protocols/oauth2#expiration
- Google Drive scopes: https://developers.google.com/workspace/drive/api/guides/api-specific-auth
- Drive downloads/exports: https://developers.google.com/workspace/drive/api/guides/manage-downloads
- Azure interactive login: https://learn.microsoft.com/en-us/cli/azure/authenticate-azure-cli-interactively
- Azure Container Apps jobs: https://learn.microsoft.com/en-us/azure/container-apps/jobs
- Job CLI quickstart: https://learn.microsoft.com/en-us/azure/container-apps/jobs-get-started-cli
- Azure Blob versioning: https://learn.microsoft.com/en-us/azure/storage/blobs/versioning-overview
- Azure Storage authorization: https://learn.microsoft.com/en-us/azure/storage/blobs/authorize-access-azure-active-directory
- rclone non-destructive copy semantics: https://rclone.org/commands/rclone_copy/

**Deliverable:** a genuine CLI + deployable cloud worker that provisions and operates an independent backup for two real account pairs, with observed backup and restoration evidence. If a live test is blocked, the status is "implemented, live validation pending", not "production ready".
