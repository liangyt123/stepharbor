param(
    [ValidateSet('online','offline','lean','copilot','jev')][string]$Mode = 'online'
)
$ErrorActionPreference = 'Stop'
function Invoke-Checked([string]$Command, [string[]]$Arguments) {
    & $Command @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Command failed: $LASTEXITCODE" }
}
Push-Location (Join-Path $PSScriptRoot '../../..')
try {
    Get-Command go, python -ErrorAction Stop | Out-Null
    if ($Mode -ne 'offline') {
        Get-Command ollama, docker -ErrorAction Stop | Out-Null
        Invoke-Checked ollama @('list')
        Invoke-Checked docker @('compose','version')
        foreach ($Model in @('phi4-mini-reasoning','qwen2.5:0.5b','nomic-embed-text')) {
            Invoke-Checked ollama @('pull',$Model)
        }
        Invoke-Checked docker @('compose','-f','examples/math-discovery/compose.yaml','up','-d')
        $Ready = $false
        for ($i = 0; $i -lt 30; $i++) {
            try {
                $Response = Invoke-WebRequest -UseBasicParsing 'http://127.0.0.1:6333/readyz' -TimeoutSec 2
                if ($Response.StatusCode -eq 200) { $Ready = $true; break }
            } catch { Start-Sleep -Seconds 1 }
        }
        if (-not $Ready) { throw 'Qdrant is not ready' }
    }
    if ($Mode -in @('lean','copilot')) {
        Get-Command lake -ErrorAction Stop | Out-Null
        $Project = if ($Mode -eq 'copilot') { 'lean-copilot' } else { 'lean' }
        Push-Location "examples/math-discovery/$Project"
        try {
            if (-not (Test-Path 'lake-manifest.json')) { Invoke-Checked lake @('update') }
            Invoke-Checked lake @('exe','cache','get')
            if ($Mode -eq 'copilot') {
                Invoke-Checked lake @('exe','LeanCopilot/download')
                Invoke-Checked lake @('build','LeanCopilot')
            }
        } finally { Pop-Location }
    }
    if ($Mode -eq 'jev') {
        Invoke-WebRequest -UseBasicParsing 'http://127.0.0.1:8008/openapi.json' -TimeoutSec 5 | Out-Null
    }
    Invoke-Checked go @('test','-count=1','./examples/math-discovery')
    Write-Host "Setup complete. Run: powershell -File examples/math-discovery/scripts/run.ps1 -Mode $Mode -Id research-001"
} finally { Pop-Location }
