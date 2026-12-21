$ErrorActionPreference = "Stop"

$scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$projectRoot = Split-Path -Parent $scriptDir
$downloadsDir = Join-Path $projectRoot "downloads"
$outExe = Join-Path $downloadsDir "HexAramAssistant.exe"
$outSha = Join-Path $downloadsDir "HexAramAssistant.exe.sha256"
$outManifest = Join-Path $downloadsDir "release.json"
$srcMetaPath = Join-Path $scriptDir "release.json"

New-Item -ItemType Directory -Force -Path $downloadsDir | Out-Null

$releaseMeta = $null
if (Test-Path $srcMetaPath) {
  $releaseMeta = Get-Content -Path $srcMetaPath -Raw -Encoding UTF8 | ConvertFrom-Json
}
$appVersion = if ($releaseMeta -and $releaseMeta.version) { [string]$releaseMeta.version } else { "2.2.0" }
$githubRepo = if ($releaseMeta -and $releaseMeta.githubRepo) { [string]$releaseMeta.githubRepo } else { "ekko030120/hex-aram-ledger" }
$githubTag = "v$appVersion"
$highlights = if ($releaseMeta -and $releaseMeta.highlights) { [string]$releaseMeta.highlights } else { "" }
$notes = @()
if ($releaseMeta -and $releaseMeta.notes) {
  foreach ($n in $releaseMeta.notes) {
    $notes += [string]$n
  }
}
$minAutoVer = if ($releaseMeta -and $releaseMeta.minAutoUpdateVersion) { [string]$releaseMeta.minAutoUpdateVersion } else { "2.2.0" }

Push-Location $scriptDir
try {
  Write-Host "[1/4] Running Go unit tests..."
  go test -v ./...
  if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

  Write-Host "[2/4] Building standalone Windows desktop binary v$appVersion ($outExe)..."
  $env:GOOS = "windows"
  $env:GOARCH = "amd64"
  $env:CGO_ENABLED = "0"
  $ldflags = "-s -w -H=windowsgui -X hex-aram-assistant/internal/engine.AppVersion=$appVersion"
  go build -buildvcs=false -trimpath -ldflags $ldflags -o $outExe ./cmd/hex-aram-assistant
  if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

  Write-Host "[3/4] Computing SHA-256 checksum..."
  $exeInfo = Get-Item $outExe
  $hash = (Get-FileHash -Path $outExe -Algorithm SHA256).Hash.ToLowerInvariant()
  $utf8NoBom = New-Object System.Text.UTF8Encoding($false)
  [System.IO.File]::WriteAllText($outSha, "$hash  HexAramAssistant.exe`n", $utf8NoBom)

  Write-Host "[4/4] Writing release manifest ($outManifest)..."
  $publishedAt = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
  $manifestObj = [ordered]@{
    version              = $appVersion
    filename             = "HexAramAssistant.exe"
    size                 = [int64]$exeInfo.Length
    sha256               = $hash
    publishedAt          = $publishedAt
    url                  = "/downloads/HexAramAssistant.exe"
    sha256Url            = "/downloads/HexAramAssistant.exe.sha256"
    highlights           = $highlights
    notes                = $notes
    githubRepo           = $githubRepo
    githubTag            = $githubTag
    releasePageUrl       = "https://github.com/$githubRepo/releases/tag/$githubTag"
    mirrors              = @(
      "https://gh-proxy.com/https://github.com/$githubRepo/releases/download/$githubTag/HexAramAssistant.exe",
      "https://github.com/$githubRepo/releases/download/$githubTag/HexAramAssistant.exe",
      "https://github.com/$githubRepo/releases/latest/download/HexAramAssistant.exe",
      "https://ghfast.top/https://github.com/$githubRepo/releases/download/$githubTag/HexAramAssistant.exe"
    )
    minAutoUpdateVersion = $minAutoVer
  }
  if ($releaseMeta -and ($releaseMeta.PSObject.Properties.Name -contains "notice") -and $releaseMeta.notice) {
    $manifestObj["notice"] = $releaseMeta.notice
  }
  $manifestJson = (($manifestObj | ConvertTo-Json -Depth 5) -replace "`r`n", "`n") + "`n"
  [System.IO.File]::WriteAllText($outManifest, $manifestJson, $utf8NoBom)

  $sizeMB = [Math]::Round($exeInfo.Length / 1MB, 2)
  Write-Host "[OK] Built $outExe v$appVersion ($sizeMB MB, $($exeInfo.Length) bytes)"
  Write-Host "     SHA-256: $hash"
  Write-Host "     Manifest: $outManifest"
} finally {
  Pop-Location
}
