# CLI acceptance record

## Build from source

Install Go matching the version in go.mod with toolchain downloads enabled. From the repository root, run `./check.ps1` from PowerShell on Windows. The script verifies modules, runs tests, vet and secret scanning, builds a static Linux amd64 worker, embeds it into the Windows CLI and tests a local registry push and digest pull. Outputs include bin/Ahasva.exe, bin/worker, bin/worker.tar, bin/image-digest.txt, bin/SHA256SUMS and bin/THIRD_PARTY_NOTICES.txt. Keep the matching executable for setup retries. For a portable CLI build from a clean checkout, run these shell commands on macOS or Linux.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -buildvcs=false -ldflags '-s -w -buildid=' -o internal/image/worker ./cmd/worker
CGO_ENABLED=0 go build -trimpath -buildvcs=false -tags bundled -ldflags '-s -w -buildid=' -o ahasva ./cmd/ahasva
```

The canonical image is assembled by internal/image from the compiled executable in one deterministic tar layer. It runs as UID and GID 65532 with embedded fallback CA roots. The Dockerfile is an alternative local packaging recipe and can yield a different digest. No public image is required or published. The manual CI workflow builds private candidate artifacts. Public distribution rights remain reserved pending the maintainer's license choice.

## 2026-12-18 local candidate

**Implemented, live validation pending.** The authorized tester could not sign in yet. No Azure resource changes were attempted. There is no live execution ID, authenticated inventory, cloud verification report or live restored digest to report.

The removed Win32 entry point populated its screens from synthetic subscription and Drive responses. The previous worker backed up one hardcoded generation into memory. The old archive invented versions and capped each item at 4 MiB. The replacement reuses the Desktop OAuth parser, PKCE, state and callback handling, ID-based naming and safe filename strategy. The production paths are the official Drive client, Azure SDK block blobs, Azure CLI authentication and HTTPS Resource Manager calls. Fixture transports live only in Go tests.

### Observed local results

Windows amd64 target, Go 1.26.12, Azure CLI 2.69.0. The installed CLI's isolated version command was exercised without Azure login. Docker Desktop's engine was unavailable. The image was assembled from the compiled Linux ELF with go-containerregistry. A temporary loopback registry in the bundled image test accepted a push and served the pinned manifest, configuration and layer. The pulled file matched the embedded worker, with the expected Linux architecture, entrypoint and non-root user. This does not establish managed-identity pull or runtime compatibility in Azure.

```text
check.ps1                                      exit 0
profiles list (no saved profiles)             exit 0
setup (blank JSON path)                       exit 2
status --profile missing                      exit 2
TestFlagsAndSelection                         PASS
TestSDKReadOnlyWalkAndExports                 PASS
TestQuotaRetryAndHostGuard                    PASS
TestConsent / TestLoopback                    PASS
TestStartAndAccessBoundaries                  PASS
TestProtectionDrift / TestJobAndProfiles      PASS
TestAzureCLIInstallation                      PASS
TestArchiveLifecycle                          PASS
TestPackPublishAndPull                        PASS
```

The check includes go mod verify, go vet, repository scanning, CLI help and generation of bin/THIRD_PARTY_NOTICES.txt. Windows intermittently denied starting newly compiled test executables. The successful build compiled them first, waited for scanning, then ran them with a timeout. No antivirus or execution-policy settings were changed.

A local HTTP test using the Blob SDK exercised staged uploads, unchanged skips, full reads, missing/corrupt versions, restricted items, changing inventory, lease conflict, duplicate Unicode names, empty folders, retained versions and restore. The following SHA-256 values matched the original test bytes on disk after restore. The document fixture is arbitrary test data. No Google document was converted in this test.

| Fixture | SHA-256 |
| --- | --- |
| 9 MiB binary | `e5786e1fccb521d793e86a1eb5ffbe4b06fac74fdc01c7e3d494e51ac49101ed` |
| Small binary and retained version | `2689367b205c16ce32ed4200942b8b8b1e262dfc70d9bc9fbc77c49699a4f1df` |
| Export-shaped payload | `d46aee08cc49f6d1eb41800c1d6bab4506c960c700cff0efffe490d7cb1de5e3` |

### Candidate SHA-256

| Artifact | Digest |
| --- | --- |
| Windows CLI | `750249f6cf417609736237182e3b57ffac3ff3cb58ffc971052fa705cb262a20` |
| Linux amd64 CLI, cross-compiled only | `0e71b88d91ae0e5fc81d30d365d987b887d773a241efc635e55a732fefc7f68f` |
| macOS arm64 CLI, cross-compiled only | `d30488a063bed70cea484ff9a4d3949fdf1f5444e9a64efec347354ee5745de6` |
| Linux worker | `47d1c4f93fef82b4cdcd866942c44ebb93a80f7633ff96150b70f30273d383cf` |
| Container archive | `44661a6d3be5aa14d9586a97aec091408729bc91e833b390d20026f8aa8bd4a5` |
| Registry image manifest | `sha256:fdd32ecd5c30ea8b3f10bb0ab0aed12fd354216951e6bff4489887d0f0a65f6f` |

## Live gates blocked pending authentication

Use dedicated fixtures prepared separately by the account owner. Record timestamps, exit codes, redacted execution IDs, inventory counts, run IDs and independently compared SHA-256 values. Never attach credentials, debug traces, OAuth callback links or private manifests.

- [ ] Run `.\bin\Ahasva.exe setup --profile test-a` using authorized Google A and Azure A. Check actual tenant, scope, refresh, deployment and price preview before confirming charges. Verify provider registration, user and worker scopes, TLS, disabled keys, anonymous rejection, retention, versioning and registry digest.
- [ ] Inspect `status --profile test-a` and `logs --profile test-a` until the initial job reaches a terminal state. Confirm image pull and compare the latest backup inventory by ID with nested and empty folders, duplicate names, Unicode, a large binary, small files and real Docs, Sheets and Slides. Check each restriction and unsupported export individually.
- [ ] Run `verify --profile test-a --full` and `restore --profile test-a --destination D:\Recovery`. Independently compare binaries with Get-FileHash, verify export digests and open each supported export. Confirm restore still works without Google access.
- [ ] Have the fixture owner change, add and remove items separately. Rerun with `run --profile test-a`. Check unchanged counts, retained files and previous versions with `status --history` and `restore --run UUID --id DRIVE_ID`.
- [ ] Exercise interrupted provisioning and transfers, concurrent starts, lease expiry, RBAC delays, revoked authorization, reconnect, unrelated identities, quota and network errors. Inspect logs and artifacts for unintended disclosures.
- [ ] Observe a scheduled execution while the laptop is off. Verify refresh beyond the access-token lifetime and monitor beyond the seven-day testing window.
- [ ] On a fresh machine or profile, repeat setup, upload, full verification and restore with `setup --profile test-b` using a genuinely separate Google account B and Azure subscription B. Verify isolation.

The registry route, resource definitions, role requirements and all command behavior against Azure remain unverified until these checks pass. No production release has been published.
