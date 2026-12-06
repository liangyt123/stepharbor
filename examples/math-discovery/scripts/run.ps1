param(
    [ValidateSet('online','offline','lean','copilot','jev')][string]$Mode = 'online',
    [Parameter(Mandatory=$true)][ValidatePattern('^[a-zA-Z0-9_-]+$')][string]$Id,
    [switch]$Resume
)
$ErrorActionPreference = 'Stop'
Push-Location (Join-Path $PSScriptRoot '../../..')
$Temp = $null
try {
    $Out = 'examples/math-discovery/results'
    New-Item -ItemType Directory -Force $Out | Out-Null
    $Report = Join-Path $Out "$Id.json"
    $Temp = Join-Path (Resolve-Path $Out) ('.report.' + [Guid]::NewGuid().ToString())
    $RunArgs = @('-adaptive','-research-goals','-rounds','10','-max-candidates','32','-timeout','90m','-id',$Id,'-db',"$Out/research.db")
    if ($Mode -eq 'offline') { $RunArgs += '-offline' }
    else {
        $RunArgs += @('-shared-memory','-decision-model','qwen2.5:0.5b')
        switch ($Mode) {
            lean { $RunArgs += @('-lean-project','examples/math-discovery/lean') }
            copilot { $RunArgs += @('-lean-project','examples/math-discovery/lean-copilot','-lean-search') }
            jev { $RunArgs += '-jev' }
        }
    }
    if ($Resume) { $RunArgs += '-resume' }
    & go run ./examples/math-discovery @RunArgs | Set-Content -Encoding UTF8 $Temp
    if ($LASTEXITCODE -ne 0) { throw 'Research failed; SQLite state remains available' }
    & python examples/math-discovery/tools/check_report.py $Temp
    if ($LASTEXITCODE -ne 0) { throw 'Report validation failed' }
    Move-Item -Force $Temp $Report
    Write-Host "Report: $Report"
} finally {
    if ($Temp -and (Test-Path $Temp)) { Remove-Item -Force $Temp }
    Pop-Location
}
