$ErrorActionPreference = 'Stop'
Get-Command go, ollama -ErrorAction Stop | Out-Null
$env:OLLAMA_NUM_PARALLEL = '1'
$env:OLLAMA_MAX_LOADED_MODELS = '1'
ollama pull phi4-mini-reasoning
if ($LASTEXITCODE -ne 0) { throw 'Ollama pull failed' }
Write-Host 'From repository root: go run ./examples/math-discovery -id math-local-001'
