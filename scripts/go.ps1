param([Parameter(ValueFromRemainingArguments=$true)][string[]]$GoArgs)
$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path -Parent $PSScriptRoot
$env:GOPATH = Join-Path $projectRoot 'work\gopath'
$env:GOMODCACHE = Join-Path $projectRoot 'work\gomodcache'
$env:GOCACHE = Join-Path $projectRoot 'work\gocache'
$env:GOTMPDIR = Join-Path $projectRoot 'work\tmp'
$env:TEMP = $env:GOTMPDIR
$env:TMP = $env:GOTMPDIR
$env:GOTOOLCHAIN = 'local'
New-Item -ItemType Directory -Path $env:GOTMPDIR -Force | Out-Null
Push-Location -LiteralPath $projectRoot
try { & (Join-Path $projectRoot 'tools\go\bin\go.exe') @GoArgs; exit $LASTEXITCODE } finally { Pop-Location }
