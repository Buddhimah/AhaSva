$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot
$env:GOARCH = 'amd64'
$env:GOOS = 'windows'
$env:CGO_ENABLED = '0'
New-Item -ItemType Directory -Force bin/test-work | Out-Null
$env:GOTMPDIR = (Resolve-Path bin/test-work).Path
function Invoke-AhasvaGo {
    & go @args
    if ($LASTEXITCODE -ne 0) { throw 'Go check failed' }
}
& .\scan.ps1
Invoke-AhasvaGo version
Invoke-AhasvaGo mod verify
# Run separately compiled binaries after Windows has scanned new executables.
$packages = Invoke-AhasvaGo list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' ./...
$tests = @()
foreach ($package in $packages) {
    if (!$package) {continue}
    $test = Join-Path $env:GOTMPDIR ($package.Replace('/','-') + '.test.exe')
    Invoke-AhasvaGo test -c -o $test $package
    $tests += $test
}
if (!$tests.Count) {throw 'No test packages found'}
Start-Sleep -Seconds 3
foreach ($test in $tests) {
    & $test '-test.v' '-test.timeout=5m'
    if ($LASTEXITCODE) {throw "Test failed in $test"}
}
Invoke-AhasvaGo vet ./...
$flags = @('-trimpath','-buildvcs=false','-ldflags','-s -w -buildid=')
$env:GOOS = 'linux'
try { Invoke-AhasvaGo build @flags -o bin/worker ./cmd/worker }
finally { $env:GOOS = 'windows' }
Copy-Item -LiteralPath bin/worker -Destination internal/image/worker -Force
Invoke-AhasvaGo test -c -tags bundled -o bin/test-work/image.test.exe ./internal/image
Invoke-AhasvaGo build @flags -tags bundled -o bin/package-worker.exe ./cmd/package-worker
Start-Sleep -Seconds 3
& .\bin\test-work\image.test.exe '-test.timeout=3m'
if ($LASTEXITCODE) {throw 'Local registry test failed'}
$digest = & .\bin\package-worker.exe
if ($LASTEXITCODE -or $digest -notmatch '^sha256:[a-f0-9]{64}$') { throw 'Image packaging failed' }
$digest | Set-Content -Encoding ascii bin/image-digest.txt
Invoke-AhasvaGo build @flags -tags bundled -o bin/Ahasva.exe ./cmd/ahasva
Start-Sleep -Seconds 3
& .\bin\Ahasva.exe help
if ($LASTEXITCODE) {throw 'CLI smoke failed'}
$artifacts = @('bin/Ahasva.exe','bin/worker','bin/worker.tar','bin/image-digest.txt')
Get-FileHash $artifacts | ForEach-Object {
    $_.Hash.ToLowerInvariant() + '  ' + (Split-Path -Leaf $_.Path)
} | Set-Content -Encoding ascii bin/SHA256SUMS
Get-Content bin/SHA256SUMS,bin/image-digest.txt
& .\notices.ps1
