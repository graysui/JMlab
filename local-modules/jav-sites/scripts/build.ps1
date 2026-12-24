param(
    [string]$Module = 'missav',
    [ValidateSet('windows', 'linux', 'all')]
    [string]$Target = 'all',
    [string]$GoBin = ''
)

$ErrorActionPreference = 'Stop'
$repoRoot = Split-Path $PSScriptRoot -Parent
$jmlabRoot = Split-Path (Split-Path $repoRoot -Parent) -Parent

if (-not $GoBin) {
    $cachedGo = Join-Path $jmlabRoot '.build-temp\devtoolchain\go\bin\go.exe'
    if (Test-Path -LiteralPath $cachedGo) {
        $GoBin = $cachedGo
        if (-not $env:GOPATH) { $env:GOPATH = Join-Path $jmlabRoot '.build-temp\devtoolchain\gopath' }
        if (-not $env:GOCACHE) { $env:GOCACHE = Join-Path $jmlabRoot '.build-temp\devtoolchain\gocache' }
        if (-not $env:GOTMPDIR) { $env:GOTMPDIR = Join-Path $jmlabRoot '.build-temp\devtoolchain\tmp' }
    } else {
        $GoBin = 'go'
    }
}

$modDir = Join-Path $repoRoot (Join-Path 'modules' $Module)
$manifestPath = Join-Path $modDir 'manifest.json'
if (-not (Test-Path -LiteralPath $manifestPath)) {
    throw "未找到模块清单：$manifestPath"
}

$distDir = Join-Path $repoRoot 'dist'
New-Item -ItemType Directory -Path $distDir -Force | Out-Null

function Build-Platform([string]$goos, [string]$goarch) {
    $manifest = Get-Content -LiteralPath $manifestPath -Raw -Encoding UTF8 | ConvertFrom-Json
    $exeRel = if ($goos -eq 'windows') { 'bin/provider.exe' } else { 'bin/provider' }
    $stage = Join-Path $distDir ("stage-$($manifest.id)-$goos-$goarch")
    if (Test-Path -LiteralPath $stage) { Remove-Item -LiteralPath $stage -Recurse -Force }
    New-Item -ItemType Directory -Path (Join-Path $stage 'bin') -Force | Out-Null

    $prevOS = $env:GOOS; $prevArch = $env:GOARCH; $prevCGO = $env:CGO_ENABLED
    try {
        $env:CGO_ENABLED = '0'
        $env:GOOS = $goos
        $env:GOARCH = $goarch
        & $GoBin -C $repoRoot build -buildvcs=false -trimpath -ldflags='-s -w' -o (Join-Path $stage $exeRel) ("./modules/$Module/cmd/provider")
        if ($LASTEXITCODE -ne 0) { throw "构建失败 ($goos/$goarch)" }
    } finally {
        $env:GOOS = $prevOS; $env:GOARCH = $prevArch; $env:CGO_ENABLED = $prevCGO
    }

    $manifest.runtime = [pscustomobject]@{ os = $goos; arch = $goarch; executable = $exeRel }
    if ($manifest.transport.PSObject.Properties['url']) { $manifest.transport.PSObject.Properties.Remove('url') }
    if ($manifest.PSObject.Properties['entrypoint']) { $manifest.PSObject.Properties.Remove('entrypoint') }
    [IO.File]::WriteAllText((Join-Path $stage 'manifest.json'), ($manifest | ConvertTo-Json -Depth 50), [Text.UTF8Encoding]::new($false))

    $zipName = "$($manifest.id)-$($manifest.version)-$goos-$goarch.zip"
    $zipPath = Join-Path $distDir $zipName
    Push-Location $stage
    try {
        & $GoBin run -buildvcs=false (Join-Path $repoRoot 'scripts/zipdir') $zipPath manifest.json $exeRel
        if ($LASTEXITCODE -ne 0) { throw "打包失败 ($zipName)" }
    } finally {
        Pop-Location
    }

    Remove-Item -LiteralPath $stage -Recurse -Force
    $hash = (Get-FileHash -LiteralPath $zipPath -Algorithm SHA256).Hash.ToLowerInvariant()
    [IO.File]::WriteAllText(($zipPath + '.sha256'), ($hash + '  ' + $zipName + "`n"), [Text.UTF8Encoding]::new($false))
    Write-Output "$zipName SHA256=$hash"
}

if ($Target -eq 'windows' -or $Target -eq 'all') { Build-Platform 'windows' 'amd64' }
if ($Target -eq 'linux' -or $Target -eq 'all') { Build-Platform 'linux' 'amd64' }
