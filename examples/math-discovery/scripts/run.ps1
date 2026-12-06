param(
    [ValidateSet('online','offline','lean','copilot','jev')][string]$Mode = 'online',
    [Parameter(Mandatory=$true)][ValidatePattern('^[a-zA-Z0-9_-]+$')][string]$Id,
    [switch]$Resume,
    [string]$Topic,
    [ValidateRange(1,8)][int]$Rounds
)
$ErrorActionPreference = 'Stop'
$RunArgs = @((Join-Path $PSScriptRoot 'bootstrap.py'),'run',$Mode,$Id)
if ($Resume) { $RunArgs += '--resume' }
if ($Topic) { $RunArgs += @('--topic',$Topic) }
if ($PSBoundParameters.ContainsKey('Rounds')) { $RunArgs += @('--rounds',"$Rounds") }
$Python = Get-Command python -ErrorAction SilentlyContinue
if ($Python) {
    & $Python.Source @RunArgs
} else {
    & py -3 @RunArgs
}
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
