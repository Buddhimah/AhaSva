# Third-party notices

Run `check.ps1` to generate `bin/THIRD_PARTY_NOTICES.txt` from the exact Go toolchain and module cache used for the two executables. The release workflow includes this file. The pinned module list is in go.mod and module checksums are in go.sum.

The runtime uses the Google Drive API Go client, the Azure SDK for Go, go-containerregistry, Google UUID, pkg/browser and Go's fallback X.509 root bundle. The CLI invokes a separately installed Microsoft Azure CLI. The Linux image contains only the compiled worker. No rclone, Azure CLI or operating system image is redistributed.
