# Forward direct Go flags to the same executable as run.sh.
$ErrorActionPreference = 'Stop'
$Root = Resolve-Path (Join-Path $PSScriptRoot '../../..')
Push-Location $Root
try {
    & go run ./examples/math-discovery @args
    $Code = $LASTEXITCODE
} finally {
    Pop-Location
}
exit $Code
