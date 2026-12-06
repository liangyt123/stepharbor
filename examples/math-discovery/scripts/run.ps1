param(
    [ValidateSet('online','offline','lean','copilot','jev')][string]$Mode = 'online',
    [Parameter(Mandatory=$true)][ValidatePattern('^[a-zA-Z0-9_-]+$')][string]$Id,
    [switch]$Resume
)
$ErrorActionPreference = 'Stop'
$RunArgs = @((Join-Path $PSScriptRoot 'bootstrap.py'),'run',$Mode,$Id)
if ($Resume) { $RunArgs += '--resume' }
$Python = Get-Command python -ErrorAction SilentlyContinue
if ($Python) {
    & $Python.Source @RunArgs
} else {
    & py -3 @RunArgs
}
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
