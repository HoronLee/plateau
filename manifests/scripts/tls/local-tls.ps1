param(
  [Parameter(Position = 0)]
  [string]$CommandName = "",

  [string]$CertDir = "manifests/traefik/certs"
)

$ErrorActionPreference = "Stop"

function Show-Usage {
  Write-Host @"
Usage:
  local-tls.ps1 generate [-CertDir DIR]
  local-tls.ps1 install  [-CertDir DIR]
  local-tls.ps1 remove   [-CertDir DIR]
"@
}

if ([string]::IsNullOrWhiteSpace($CommandName) -or $CommandName -in @("-h", "--help")) {
  Show-Usage
  if ([string]::IsNullOrWhiteSpace($CommandName)) { exit 2 }
  exit 0
}

if (-not (Get-Command step -ErrorAction SilentlyContinue)) {
  Write-Error "required command not found: step (run 'mise install' first)"
  exit 127
}

$CaCrt = Join-Path $CertDir "root_ca.crt"
$CaKey = Join-Path $CertDir "root_ca.key"
$LeafCrt = Join-Path $CertDir "local-dev.crt"
$LeafKey = Join-Path $CertDir "local-dev.key"

function Invoke-GenerateCerts {
  New-Item -ItemType Directory -Force -Path $CertDir | Out-Null

  $needCA = (-not (Test-Path $CaCrt)) -or (-not (Test-Path $CaKey))
  if (-not $needCA) {
    & step certificate needs-renewal $CaCrt --expires-in 720h *> $null
    if ($LASTEXITCODE -eq 0) { $needCA = $true }
  }
  if ($needCA) {
    & step certificate create "Plateau Local Dev Root CA" `
      $CaCrt $CaKey `
      --profile root-ca `
      --no-password `
      --insecure `
      --not-after 87600h `
      --force
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
  }

  $needLeaf = (-not (Test-Path $LeafCrt)) -or (-not (Test-Path $LeafKey))
  if (-not $needLeaf) {
    & step certificate verify $LeafCrt --roots $CaCrt --host "iam.plateau.localhost" *> $null
    if ($LASTEXITCODE -ne 0) { $needLeaf = $true }
  }
  if (-not $needLeaf) {
    & step certificate needs-renewal $LeafCrt --expires-in 720h *> $null
    if ($LASTEXITCODE -eq 0) { $needLeaf = $true }
  }
  if ($needLeaf) {
    & step certificate create "plateau.localhost" `
      $LeafCrt $LeafKey `
      --profile leaf `
      --ca $CaCrt `
      --ca-key $CaKey `
      --san "*.plateau.localhost" `
      --san "plateau.localhost" `
      --san "localhost" `
      --san "127.0.0.1" `
      --san "::1" `
      --no-password `
      --insecure `
      --not-after 8760h `
      --force
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
  }
}

switch ($CommandName) {
  "generate" { Invoke-GenerateCerts }
  "install" {
    Invoke-GenerateCerts
    $resolvedLeaf = (Resolve-Path -LiteralPath $LeafCrt).Path
    $leafObj = [System.Security.Cryptography.X509Certificates.X509Certificate2]::new($resolvedLeaf)
    $chain = [System.Security.Cryptography.X509Certificates.X509Chain]::new()
    $chain.ChainPolicy.RevocationMode = [System.Security.Cryptography.X509Certificates.X509RevocationMode]::NoCheck
    if ($chain.Build($leafObj)) {
      Write-Host "Plateau Local Dev Root CA is already trusted by Windows Certificate Store."
      exit 0
    }
    & step certificate install $CaCrt
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
  }
  "remove" {
    if (Test-Path $CaCrt) {
      & step certificate uninstall $CaCrt
      if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    } else {
      Write-Host "No local Root CA found at $CaCrt; skipping OS trust store uninstall."
    }
    Remove-Item -Force -ErrorAction SilentlyContinue @($CaCrt, $CaKey, $LeafCrt, $LeafKey)
  }
  default {
    Write-Error "unknown command: $CommandName"
    Show-Usage
    exit 2
  }
}
