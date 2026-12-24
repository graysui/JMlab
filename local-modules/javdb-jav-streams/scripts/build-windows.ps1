$ErrorActionPreference = 'Stop'
$moduleRoot = Split-Path $PSScriptRoot -Parent
$manifest = Get-Content -LiteralPath (Join-Path $moduleRoot 'manifest.json') -Raw | ConvertFrom-Json
$stage = Join-Path $moduleRoot 'dist/stage-windows-amd64'
New-Item -ItemType Directory -Path (Join-Path $stage 'bin') -Force | Out-Null
$previousOS = $env:GOOS
$previousArch = $env:GOARCH
$previousCGO = $env:CGO_ENABLED
try {
    $env:CGO_ENABLED = '0'
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    go -C $moduleRoot build -trimpath -ldflags='-s -w' -o (Join-Path $stage 'bin/provider.exe') ./cmd/provider
    if ($LASTEXITCODE -ne 0) { throw 'Module build failed' }
} finally {
    $env:GOOS = $previousOS
    $env:GOARCH = $previousArch
    $env:CGO_ENABLED = $previousCGO
}
$manifest.runtime = [pscustomobject]@{ os = 'windows'; arch = 'amd64'; executable = 'bin/provider.exe' }
$manifest.transport.PSObject.Properties.Remove('url')
$manifest.PSObject.Properties.Remove('entrypoint')
[IO.File]::WriteAllText((Join-Path $stage 'manifest.json'), ($manifest | ConvertTo-Json -Depth 50), [Text.UTF8Encoding]::new($false))
$zipName = 'javdb-jav-streams-' + $manifest.version + '-windows-amd64.zip'
Push-Location $stage
try {
    go run ../../scripts/zipdir ('../' + $zipName) manifest.json bin/provider.exe
    if ($LASTEXITCODE -ne 0) { throw 'Module packaging failed' }
} finally { Pop-Location }
$zip = Join-Path $moduleRoot ('dist/' + $zipName)
$hash = (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash.ToLowerInvariant()
[IO.File]::WriteAllText(($zip + '.sha256'), ($hash + '  ' + $zipName + [Environment]::NewLine), [Text.UTF8Encoding]::new($false))
Write-Output ($zipName + ' SHA256=' + $hash)
