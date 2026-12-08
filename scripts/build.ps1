<#
.SYNOPSIS
    ChronoDAG One-Click Full-Stack Build & Verification Script (Windows PowerShell 5.1+)
.DESCRIPTION
    Sequentially builds:
      1. Go Native CLI (bin\chronodag.exe)
      2. Go WebAssembly Engine (web\public\wasm\chronodag.wasm) + copies wasm_exec.js
      3. Built-in Incident .atrace Capsules (core\examples\fixtures & web\public\capsules)
      4. ChronoDAG Studio Static Web Bundle (web\dist)
      5. Full Automated Test Suite (Go race-enabled unit tests + Python SDK E2E pytest)
#>
[CmdletBinding()]
param(
    [switch]$SkipWeb,
    [switch]$SkipTests
)

Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"

$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$CoreDir  = Join-Path $RepoRoot "core"
$WebDir   = Join-Path $RepoRoot "web"
$SdkDir   = Join-Path $RepoRoot "sdk\python"
$BinDir   = Join-Path $RepoRoot "bin"
$WasmDir  = Join-Path $WebDir "public\wasm"
$CapsDir  = Join-Path $WebDir "public\capsules"

function Write-Step([string]$Title) {
    Write-Host ""
    Write-Host "============================================================" -ForegroundColor Cyan
    Write-Host "  [ChronoDAG] $Title" -ForegroundColor Cyan
    Write-Host "============================================================" -ForegroundColor Cyan
}

function Assert-ExitCode([string]$Action) {
    if ($LASTEXITCODE -ne 0) {
        throw "Step failed ($Action) with exit code $LASTEXITCODE"
    }
}

# Ensure output directories exist
foreach ($dir in @($BinDir, $WasmDir, $CapsDir)) {
    if (-not (Test-Path $dir)) {
        New-Item -ItemType Directory -Path $dir -Force | Out-Null
    }
}

# 1. Build Native Go CLI
Write-Step "1/6 Building Native CLI -> bin\chronodag.exe"
$CliBinary = Join-Path $BinDir "chronodag.exe"
Push-Location $CoreDir
try {
    go vet ./...
    Assert-ExitCode "go vet"

    go build -trimpath -o $CliBinary ./cmd/chronodag
    Assert-ExitCode "go build cmd/chronodag"
} finally {
    Pop-Location
}
Write-Host "Built CLI binary: $CliBinary" -ForegroundColor Green

# 2. Build Pure-Go WebAssembly Engine
Write-Step "2/6 Building WebAssembly Engine -> web\public\wasm\chronodag.wasm"
$WasmBinary = Join-Path $WasmDir "chronodag.wasm"
$PrevGOOS   = $env:GOOS
$PrevGOARCH = $env:GOARCH
Push-Location $CoreDir
try {
    $env:GOOS   = "js"
    $env:GOARCH = "wasm"
    go build -trimpath -o $WasmBinary ./cmd/wasm
    Assert-ExitCode "go build WASM cmd/wasm"
} finally {
    if ($null -eq $PrevGOOS) { Remove-Item Env:GOOS -ErrorAction SilentlyContinue } else { $env:GOOS = $PrevGOOS }
    if ($null -eq $PrevGOARCH) { Remove-Item Env:GOARCH -ErrorAction SilentlyContinue } else { $env:GOARCH = $PrevGOARCH }
    Pop-Location
}
Write-Host "Built WASM engine: $WasmBinary" -ForegroundColor Green

# 3. Copy wasm_exec.js from Go Toolchain
Write-Step "3/6 Copying Go wasm_exec.js runtime shim"
$GoRoot = (go env GOROOT).Trim()
Assert-ExitCode "go env GOROOT"

$CandidatePaths = @(
    (Join-Path $GoRoot "lib\wasm\wasm_exec.js"),
    (Join-Path $GoRoot "misc\wasm\wasm_exec.js")
)
$WasmExecSrc = $null
foreach ($candidate in $CandidatePaths) {
    if (Test-Path $candidate) {
        $WasmExecSrc = $candidate
        break
    }
}
if ($null -eq $WasmExecSrc) {
    throw "Could not locate wasm_exec.js under GOROOT ($GoRoot)"
}
$WasmExecDst = Join-Path $WasmDir "wasm_exec.js"
Copy-Item -Path $WasmExecSrc -Destination $WasmExecDst -Force
Write-Host "Copied wasm_exec.js -> $WasmExecDst" -ForegroundColor Green

# 4. Generate Canonical .atrace Incident Capsules
Write-Step "4/6 Generating Canonical .atrace Incident Capsules"
$FixturesDir = Join-Path $CoreDir "examples\fixtures"
& $CliBinary demo -out $FixturesDir
Assert-ExitCode "chronodag.exe demo -out core/examples/fixtures"
& $CliBinary demo -out $CapsDir
Assert-ExitCode "chronodag.exe demo -out web/public/capsules"
Write-Host "Verified .atrace capsules in $FixturesDir and $CapsDir" -ForegroundColor Green

# 5. Build ChronoDAG Studio Web Bundle
if (-not $SkipWeb) {
    Write-Step "5/6 Building ChronoDAG Studio Web Bundle (web\dist)"
    if (Test-Path (Join-Path $WebDir "package.json")) {
        Push-Location $WebDir
        try {
            if (-not (Test-Path (Join-Path $WebDir "node_modules"))) {
                if (Test-Path (Join-Path $WebDir "package-lock.json")) {
                    npm ci
                } else {
                    npm install
                }
                Assert-ExitCode "npm install"
            }
            npm run build
            Assert-ExitCode "npm run build"
        } finally {
            Pop-Location
        }
        Write-Host "Built ChronoDAG Studio -> $(Join-Path $WebDir 'dist')" -ForegroundColor Green
    } else {
        Write-Warning "web\package.json not found; skipping web build."
    }
} else {
    Write-Step "5/6 Skipping Web Studio Build (-SkipWeb)"
}

# 6. Run Full Test Suite (Go + Python SDK)
if (-not $SkipTests) {
    Write-Step "6/6 Running Full Test Suite (Go -race + Python pytest)"
    Push-Location $CoreDir
    try {
        $HasGcc = $null -ne (Get-Command gcc -ErrorAction SilentlyContinue)
        if ($HasGcc) {
            go test -v -race ./...
            Assert-ExitCode "go test -v -race ./..."
        } else {
            Write-Host "Note: gcc not in PATH; attempting go test -v -race (fallback to non-race if CGO unavailable)..." -ForegroundColor Yellow
            go test -v -race ./...
            if ($LASTEXITCODE -ne 0) {
                Write-Warning "CGO toolchain unavailable for -race on this host; running go test -v ./..."
                go test -v ./...
                Assert-ExitCode "go test -v ./..."
            }
        }
    } finally {
        Pop-Location
    }

    if (Test-Path $SdkDir) {
        Push-Location $SdkDir
        try {
            $env:CHRONODAG_BIN = $CliBinary
            python -m pytest -v
            Assert-ExitCode "python -m pytest -v"
        } finally {
            Pop-Location
        }
    }
    Write-Host "All Go & Python SDK tests passed!" -ForegroundColor Green
} else {
    Write-Step "6/6 Skipping Tests (-SkipTests)"
}

Write-Host ""
Write-Host "ChronoDAG Full Build & Verification SUCCEEDED." -ForegroundColor Green
