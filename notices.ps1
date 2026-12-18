$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot
$modules = @()
foreach ($platform in @('windows','linux')) {
    $env:GOOS = $platform
    $modules += go list -deps -tags bundled -f '{{with .Module}}{{.Path}}|{{.Version}}|{{.Dir}}{{end}}' ./cmd/ahasva ./cmd/worker
    if ($LASTEXITCODE) {throw 'Dependency enumeration failed'}
}
$env:GOOS = 'windows'
$goroot = go env GOROOT
$lines = @('Third-party notices for Ahasva', 'Go standard library', (Get-Content -Raw -LiteralPath (Join-Path $goroot 'LICENSE')))
foreach ($row in ($modules | Sort-Object -Unique)) {
    if (!$row -or $row.StartsWith('ahasva|')) {continue}
    $name,$version,$dir = $row.Split('|')
    $lines += "$name $version"
    $files = Get-ChildItem -LiteralPath $dir -File | Where-Object { $_.Name -match '^(LICENSE|COPYING|NOTICE)([.-].*)?$' }
    if (!$files) { throw "License missing for $name" }
    foreach ($file in $files) { $lines += Get-Content -Raw -LiteralPath $file.FullName -Encoding utf8 }
}
[IO.File]::WriteAllLines((Join-Path $PSScriptRoot 'bin/THIRD_PARTY_NOTICES.txt'), [string[]]$lines, [Text.UTF8Encoding]::new($false))
