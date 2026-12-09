param(
    [string]$GoExecutable = 'go',
    [Parameter(ValueFromRemainingArguments=$true)][string[]]$GoArgs
)
$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path -Parent $PSScriptRoot
$goCommand = Get-Command -Name $GoExecutable -CommandType Application -ErrorAction Stop
Push-Location -LiteralPath $projectRoot
try { & $goCommand.Source @GoArgs; exit $LASTEXITCODE } finally { Pop-Location }
