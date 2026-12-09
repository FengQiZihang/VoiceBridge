param([string]$RelayUrl = 'http://43.133.233.235/voicebridge')
$ErrorActionPreference = 'Stop'
if ($RelayUrl -notmatch '^http://[a-zA-Z0-9.:/_-]+$') { throw 'Relay URL contains unsupported characters' }
$projectRoot = Split-Path -Parent $PSScriptRoot
$wrapper = Join-Path $PSScriptRoot 'go.ps1'
$distRoot = Join-Path $projectRoot 'dist'
New-Item -ItemType Directory -Path $distRoot -Force | Out-Null
$env:CGO_ENABLED = '0'
& $wrapper -GoArgs @('test','./...')
if ($LASTEXITCODE -ne 0) { throw 'Tests failed' }
& $wrapper -GoArgs @('vet','-unsafeptr=false','./...')
if ($LASTEXITCODE -ne 0) { throw 'Vet failed' }
foreach ($arch in @('amd64','arm64')) {
    $env:GOOS='windows'; $env:GOARCH=$arch
    & $wrapper -GoArgs @('build','-trimpath','-ldflags',"-s -w -H windowsgui -X main.defaultRelay=$RelayUrl",'-o',(Join-Path $distRoot "VoiceBridge-windows-$arch.exe"),'./cmd/voicebridge')
    if ($LASTEXITCODE -ne 0) { throw "Windows $arch build failed" }
}
$env:GOOS='linux'; $env:GOARCH='amd64'
& $wrapper -GoArgs @('build','-trimpath','-ldflags','-s -w','-o',(Join-Path $distRoot 'voicebridge-relay-linux-amd64'),'./cmd/relay')
if ($LASTEXITCODE -ne 0) { throw 'Linux build failed' }
Remove-Item Env:GOOS,Env:GOARCH -ErrorAction SilentlyContinue
$artifacts = @('VoiceBridge-windows-amd64.exe','VoiceBridge-windows-arm64.exe','voicebridge-relay-linux-amd64')
$artifacts | ForEach-Object { Get-Item -LiteralPath (Join-Path $distRoot $_) } | ForEach-Object {
    $hash=(Get-FileHash -LiteralPath $_.FullName -Algorithm SHA256).Hash.ToLowerInvariant()
    "$hash  $($_.Name)"
} | Set-Content -LiteralPath (Join-Path $distRoot 'SHA256SUMS.txt') -Encoding ascii
