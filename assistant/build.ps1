$ErrorActionPreference = "Stop"

$scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$projectRoot = Split-Path -Parent $scriptDir
$downloadsDir = Join-Path $projectRoot "downloads"
$outExe = Join-Path $downloadsDir "HexAramAssistant.exe"
$outSha = Join-Path $downloadsDir "HexAramAssistant.exe.sha256"

New-Item -ItemType Directory -Force -Path $downloadsDir | Out-Null

Push-Location $scriptDir
try {
  Write-Host "[1/3] Running Go unit tests..."
  go test -v ./...
  if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

  Write-Host "[2/3] Building standalone Windows desktop binary ($outExe)..."
  $env:GOOS = "windows"
  $env:GOARCH = "amd64"
  $env:CGO_ENABLED = "0"
  go build -trimpath -ldflags "-s -w -H=windowsgui" -o $outExe ./cmd/hex-aram-assistant
  if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

  Write-Host "[3/3] Computing SHA-256 checksum..."
  $hash = (Get-FileHash -Path $outExe -Algorithm SHA256).Hash.ToLowerInvariant()
  "$hash  HexAramAssistant.exe`n" | Set-Content -Path $outSha -NoNewline -Encoding ASCII

  $sizeMB = [Math]::Round((Get-Item $outExe).Length / 1MB, 2)
  Write-Host "[OK] Built $outExe ($sizeMB MB)"
  Write-Host "     SHA-256: $hash"
} finally {
  Pop-Location
}
