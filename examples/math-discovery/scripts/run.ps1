param(
    [ValidateSet('online','offline','lean','copilot','jev','research','discover','discover-offline')][string]$Mode = 'online',
    [Parameter(Mandatory=$true)][ValidatePattern('^[a-zA-Z0-9_-]+$')][string]$Id,
    [switch]$Resume,
    [string]$Topic,
    [ValidateRange(1,8)][int]$Rounds,
    [string]$TheoremFile,
    [ValidateRange(1,15)][int]$MaxAttempts
)
$ErrorActionPreference = 'Stop'
$RunArgs = @((Join-Path $PSScriptRoot 'bootstrap.py'),'run',$Mode,$Id)
if ($Resume) { $RunArgs += '--resume' }
if ($Topic) { $RunArgs += @('--topic',$Topic) }
if ($TheoremFile) { $RunArgs += @('--theorem-file',$TheoremFile) }
if ($PSBoundParameters.ContainsKey('MaxAttempts')) { $RunArgs += @('--max-attempts',"$MaxAttempts") }
if ($PSBoundParameters.ContainsKey('Rounds')) { $RunArgs += @('--rounds',"$Rounds") }
$Python = Get-Command python -ErrorAction SilentlyContinue
if ($Python) {
    & $Python.Source @RunArgs
} else {
    & py -3 @RunArgs
}
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
