# Security and recovery

## Common commands

Run these from the Ahasva folder in PowerShell. Replace `test-a` with your profile name. Use a different name for each Google and Azure account pair.

| Task | Command |
| --- | --- |
| Start another backup | `.\bin\Ahasva.exe run --profile test-a` |
| Check progress and recent failures | `.\bin\Ahasva.exe logs --profile test-a` |
| Change the schedule | `.\bin\Ahasva.exe schedule --profile test-a` |
| Renew Google access | `.\bin\Ahasva.exe reconnect --profile test-a` |
| Find a retained backup | `.\bin\Ahasva.exe status --profile test-a --history` |

### Restore a file or folder

Use the backup run ID from the history, which differs from the Azure execution ID. Replace `RUN_ID` and `DRIVE_ID` below with the actual values. The first command lists file names and IDs, so keep its output private.

```powershell
.\bin\Ahasva.exe status --profile test-a --run RUN_ID --items
.\bin\Ahasva.exe restore --profile test-a --run RUN_ID --id DRIVE_ID --destination "$HOME\Ahasva-Restore"
```

Omit `--id` to restore the complete tree from a selected backup. Each restore uses a new directory and records original names in `mapping.json`. Restore reads Azure without requiring Google access.

### Verification and costs

Wait for the running backup to finish before starting verification. Without `--full`, verification checks the Drive inventory, saved report, and Blob version metadata. Full verification reads stored bytes in Azure. Logs show execution history, the latest worker progress record and recent summaries. Startup failures may only appear in Azure platform events.

Setup deploys a private Basic registry and a scheduled Container Apps job. The cost preview uses an example. Check [storage](https://azure.microsoft.com/pricing/details/storage/blobs/), [registry](https://azure.microsoft.com/pricing/details/container-registry/) and [compute](https://azure.microsoft.com/pricing/details/container-apps/) rates. New profiles default to 0.5 CPU, 1 GiB and 21600 seconds. Options include `--cpu 1` or `--cpu 2` and `--timeout SECONDS` from 300 to 86400, subject to Azure validation.

After changing a Google app's publishing status, reconnect. Review [Google's personal-use and verification rules](https://support.google.com/cloud/answer/13464323).

Exit codes are 0 for successful command or observed job acceptance, 2 for invalid or canceled input, 3 for sign-in failures, 4 for incomplete coverage, 5 for deployment or configuration failure, and 6 for runtime or restore failure. An Azure job failure can also occur before a report is created.

## Accounts and scope

The Desktop grant uses [loopback OAuth with PKCE](https://developers.google.com/identity/protocols/oauth2/native-app), exact scope validation and a refresh check bound to the Drive permission ID. The CLI ignores endpoints in imported JSON. It submits the client and refresh credential in an HTTPS request body to Azure as a job secret, with a secret reference in the worker environment. The original Desktop JSON remains yours to secure. A stolen read-only grant can expose Drive content. Protect Google and Azure MFA, job configuration, role administration, ACR push credentials and administrator access.

The CLI keeps a separate Azure CLI configuration per setup session in the user configuration directory. It can contain Azure login state. Protect it as credential material. On Windows this is under %APPDATA%\ahasva\azure. The nonsecret profiles in %APPDATA%\ahasva\profiles contain account identifiers, deployment and schedule details. Keep a private backup of the profiles and the matching CLI build. A fresh setup login always uses an isolated Azure configuration. No Microsoft application secret is needed.

The worker only follows parent links under My Drive. It stores empty folders as metadata and records shortcuts with target IDs without following them. It does not cover Shared Drives, Gmail, Google Photos, native revision history, sharing or permissions. [Native exports](https://developers.google.com/workspace/drive/api/guides/manage-downloads) are DOCX, XLSX and PPTX, limited by Google to 10 MB per export and potentially lossy. Unsupported or restricted files produce item failures. Two inventory walks detect changes but cannot guarantee a point-in-time snapshot.

Data is keyed by Drive ID. File data streams serially in bounded blocks with transaction MD5, SHA-256 and source checksum checks. Retries can replay blocks. A lost stream may restart the file. Inventory and manifest memory scale with item count. Each inventory has a 45-minute limit. Very large trees may require more memory, time or another run. Replica retries are disabled. Running jobs use a renewable 60-second lease on the index. Interrupted workers may leave unused blocks or unreferenced blob versions. A new execution starts from the last published index.

## Safety boundaries

The private container uses [Entra authorization](https://learn.microsoft.com/azure/storage/blobs/authorize-access-azure-active-directory) through a reachable HTTPS endpoint. Public anonymous access and shared keys are disabled. The job receives only container Blob read/write and registry pull roles. It can overwrite blobs. Administrators may be able to delete data or change protections. [Versioning](https://learn.microsoft.com/azure/storage/blobs/versioning-overview) and 90-day blob and container soft deletion do not guarantee immutability. Changes and removals retain previous content without automatic pruning. Versions, storage, operations and registry fees may continue indefinitely.

## Troubleshooting

- If setup stops, check the selected subscription's Activity Log, providers, quotas and role permissions. The CLI requires custom-role creation. It never falls back to a role that permits deletion. For RBAC propagation, wait a few minutes. Resume with the same CLI and `setup --profile NAME` and the same Google and Azure users. Check status before starting another run. The dedicated group name is shown in the preview and profiles list. Existing resources may continue to cost money. No destructive rollback is attempted.
- For expired or revoked Google authorization, use `reconnect --profile NAME`. Use the original Google identity. For Azure authentication errors use the command again with `--device-code` if allowed. Never share codes, browser URLs, JSON, tokens or CLI debug output.
- If the local profile was lost, restore its backup, or locate the original tagged **ahasva-** resource group in the Azure portal. Run `ahasva profiles recover --profile recovered`, give the original group name and sign in to Azure. Recovery needs management read access to that account and Blob Data Reader on the original container with a committed index. It creates a local read-only profile for status, logs and restore. This works independently of Google and the job. Recreating a new deployment cannot retrieve the old versions.
- If the index or a manifest itself was overwritten, preserve the current state and inspect prior object versions in the Azure portal with an authorized administrator. Do not initialize a new backup over damaged metadata. The CLI does not automate recovery of deleted containers, deleted accounts or missing indexes.
- A failed restore can leave a partial directory. Only a successful exit after the file checks and mapping write confirms restoration. Treat filenames, manifests, object identifiers and downloaded files as private data.
