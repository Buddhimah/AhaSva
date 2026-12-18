# Ahasva

Back up your personal Google **My Drive** to private storage in your Azure account. Ahasva reads your files without changing them. Backups run in Azure every **Sunday at 02:00 UTC** by default.

## What you need

- A **Google account** and one **Desktop app** OAuth JSON file. Keep the file private and outside the Ahasva folder.
- An **Azure subscription** where you can create resources, register providers, and create and assign roles.
- **PowerShell** and the [Azure CLI](https://aka.ms/installazurecli). If you just installed it, reopen PowerShell.

If you need the JSON file, select a project in [Google Cloud Console](https://console.cloud.google.com/), enable the Google Drive API, and set up branding and audience. Open **Clients** in Google Auth Platform, create a **Desktop app** client, and download its JSON.

For ongoing backups, use Production publishing status. With an external audience in Testing, [Google access expires after seven days](https://developers.google.com/identity/protocols/oauth2#expiration).

## First backup

Open PowerShell in the Ahasva folder and run the following command. If `bin\Ahasva.exe` is missing, [build it first](docs/acceptance.md#build-from-source).

```powershell
.\bin\Ahasva.exe setup --profile test-a
```

1. Paste the **file path**, for example `C:\Users\YourName\Documents\client.json`, or drag the file into the terminal. Keep the contents private.
2. Sign in to Google and approve read-only access. Sign in to Azure, select the subscription if asked, and press Enter to accept the suggested region.
3. Review the accounts, schedule, permissions, and estimated costs. **Type `yes` only if you approve the Azure changes and charges.** Storage and registry fees can continue between runs.

Once Azure returns an **execution ID**, you can close your laptop. The ID confirms that Azure accepted the job. Check its result separately.

## Check and restore

```powershell
.\bin\Ahasva.exe status --profile test-a
```

Look for `Succeeded` and a matching `complete` backup report. If the report says `partial` or `failed`, check the listed errors. After the backup finishes, verify the stored bytes or restore the last complete backup into a new folder.

```powershell
.\bin\Ahasva.exe verify --profile test-a --full
.\bin\Ahasva.exe restore --profile test-a --destination "$HOME\Ahasva-Restore"
```

Use the same profile name on each command. For an existing backup, find its name with `.\bin\Ahasva.exe profiles list`.

**Live validation is pending.** Keep another backup until you have verified a restore. See [coverage, troubleshooting, and recovery](docs/recovery.md) for exclusions and how to restore a single file.
