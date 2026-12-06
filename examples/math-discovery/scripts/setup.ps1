param(
    [ValidateSet('online','offline','lean','copilot','jev')][string]$Mode = 'online'
)
$ErrorActionPreference = 'Stop'
$Python = Get-Command python -ErrorAction SilentlyContinue
if ($Python) {
    & $Python.Source (Join-Path $PSScriptRoot 'bootstrap.py') setup $Mode
} else {
    & py -3 (Join-Path $PSScriptRoot 'bootstrap.py') setup $Mode
}
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
