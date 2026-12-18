$ErrorActionPreference='Stop'
$pattern='(?i)(-----BEGIN [A-Z ]*PRIVATE KEY|AIza[\w-]{35}|GOCSPX-[\w-]{12,}|ya29\.[\w.-]{12,}|[?&]sig=.{8}|AccountKey=[A-Za-z0-9+/]{12}|Bearer\s+[\w.-]{16,}|(refresh_token|client_secret|access_token)"?\s*:\s*"[A-Za-z0-9._/-]{16,})'
git ls-files --cached --others --exclude-standard | ForEach-Object {
 if ((Test-Path -LiteralPath $_ -PathType Leaf) -and (Select-String -Quiet -LiteralPath $_ -Pattern $pattern)) { throw "Possible credential in $_" }
}
if ($LASTEXITCODE) {throw 'Scan failed'}
