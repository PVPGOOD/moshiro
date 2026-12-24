package agent

import (
	"fmt"
	"strings"
)

func BuildInstallCommands(origin, token string) InstallCommands {
	base := strings.TrimRight(strings.TrimSpace(origin), "/")
	if base == "" {
		base = "http://127.0.0.1:8080"
	}
	return InstallCommands{
		Token:      token,
		ShellCmd:   fmt.Sprintf("curl -fsSL %s/api/v1/agent/install/%s | sh", base, token),
		PowerShell: fmt.Sprintf("irm %s/api/v1/agent/install/%s.ps1 | iex", base, token),
	}
}

const DefaultDownloadBase = "https://github.com/PVPGOOD/moshiro/releases/latest/download"

func RenderShellScript(origin, token string) string {
	base := strings.TrimRight(strings.TrimSpace(origin), "/")
	return fmt.Sprintf(`#!/bin/sh
set -eu

BACKEND="%s"
TOKEN="%s"
INSTALL_DIR="${MOSHIRO_AGENT_DIR:-/usr/local/bin}"
CONFIG_DIR="${MOSHIRO_CONFIG_DIR:-/etc/moshiro}"
DOWNLOAD_BASE="${MOSHIRO_DOWNLOAD_BASE:-%s}"
DOWNLOAD_BASE="${DOWNLOAD_BASE%%/}"

echo "Moshiro Agent installer"
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) echo "Unsupported architecture: $ARCH" >&2; exit 1 ;;
esac

echo "Detected platform: ${OS}/${ARCH}"
mkdir -p "$INSTALL_DIR" "$CONFIG_DIR"

if [ ! -x "${INSTALL_DIR}/moshiro-agent" ] && [ "$OS" = "linux" ]; then
  ARCHIVE="moshiro-${OS}-${ARCH}.tar.gz"
  TMPDIR="$(mktemp -d)"
  trap 'rm -rf "$TMPDIR"' EXIT
  echo "Downloading ${ARCHIVE}..."
  curl -fsSL "${DOWNLOAD_BASE}/${ARCHIVE}" -o "${TMPDIR}/${ARCHIVE}"
  curl -fsSL "${DOWNLOAD_BASE}/SHA256SUMS" -o "${TMPDIR}/SHA256SUMS"
  EXPECTED="$(awk -v name="$ARCHIVE" '$2 == name || $2 == "*" name {print $1; exit}' "${TMPDIR}/SHA256SUMS")"
  if [ -z "$EXPECTED" ]; then
    echo "Checksum entry not found for ${ARCHIVE}" >&2
    exit 1
  fi
  if command -v sha256sum >/dev/null 2>&1; then
    ACTUAL="$(sha256sum "${TMPDIR}/${ARCHIVE}" | awk '{print $1}')"
  elif command -v shasum >/dev/null 2>&1; then
    ACTUAL="$(shasum -a 256 "${TMPDIR}/${ARCHIVE}" | awk '{print $1}')"
  else
    echo "sha256sum or shasum is required for checksum verification" >&2
    exit 1
  fi
  if [ "$EXPECTED" != "$ACTUAL" ]; then
    echo "Checksum mismatch for ${ARCHIVE}" >&2
    exit 1
  fi
  tar -xzf "${TMPDIR}/${ARCHIVE}" -C "$TMPDIR" moshiro-agent || tar -xzf "${TMPDIR}/${ARCHIVE}" -C "$TMPDIR" ./moshiro-agent
  mv -f "${TMPDIR}/moshiro-agent" "${INSTALL_DIR}/moshiro-agent"
  chmod 0755 "${INSTALL_DIR}/moshiro-agent"
  echo "Installed ${INSTALL_DIR}/moshiro-agent"
fi

if [ -x "${INSTALL_DIR}/moshiro-agent" ]; then
  "${INSTALL_DIR}/moshiro-agent" -backend "${BACKEND}" -enroll-token "${TOKEN}" -config "${CONFIG_DIR}/agent.json"
else
  RESP="$(curl -fsSL -X POST "${BACKEND}/api/v1/agent/enroll" \
    -H 'Content-Type: application/json' \
    -d "{\"token\":\"${TOKEN}\",\"os\":\"${OS}\",\"arch\":\"${ARCH}\"}")"
  umask 077
  printf '%%s\n' "$RESP" > "${CONFIG_DIR}/agent.json"
  echo "Node enrolled. Config saved to ${CONFIG_DIR}/agent.json"
fi
echo "Start with: ${INSTALL_DIR}/moshiro-agent -config \"${CONFIG_DIR}/agent.json\""
`, base, token, DefaultDownloadBase)
}

func RenderPowerShellScript(origin, token string) string {
	base := strings.TrimRight(strings.TrimSpace(origin), "/")
	return fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$Backend = '%s'
$Token = '%s'
$InstallDir = if ($env:MOSHIRO_AGENT_DIR) { $env:MOSHIRO_AGENT_DIR } else { Join-Path $env:ProgramData 'Moshiro' }
$ConfigDir = if ($env:MOSHIRO_CONFIG_DIR) { $env:MOSHIRO_CONFIG_DIR } else { $InstallDir }
$DownloadBase = if ($env:MOSHIRO_DOWNLOAD_BASE) { $env:MOSHIRO_DOWNLOAD_BASE.TrimEnd('/') } else { '%s' }
New-Item -ItemType Directory -Force -Path $InstallDir, $ConfigDir | Out-Null

$Arch = if ([Environment]::Is64BitOperatingSystem) {
  if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
} else {
  throw 'Unsupported architecture'
}

$AgentExe = Join-Path $InstallDir 'moshiro-agent.exe'
if (-not (Test-Path $AgentExe)) {
  $Archive = "moshiro-windows-$Arch.zip"
  $TmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("moshiro-install-" + [System.Guid]::NewGuid().ToString('N'))
  New-Item -ItemType Directory -Force -Path $TmpDir | Out-Null
  try {
    $ZipPath = Join-Path $TmpDir $Archive
    $SumsPath = Join-Path $TmpDir 'SHA256SUMS'
    Write-Host "Downloading $Archive..."
    Invoke-WebRequest -Uri "$DownloadBase/$Archive" -OutFile $ZipPath -UseBasicParsing
    Invoke-WebRequest -Uri "$DownloadBase/SHA256SUMS" -OutFile $SumsPath -UseBasicParsing
    $ExpectedLine = Get-Content $SumsPath | Where-Object { $_ -match ("\s+\*?" + [regex]::Escape($Archive) + "$") } | Select-Object -First 1
    if (-not $ExpectedLine) {
      throw "Checksum entry not found for $Archive"
    }
    $Expected = ($ExpectedLine -split '\s+')[0].ToLowerInvariant()
    $Actual = (Get-FileHash -Path $ZipPath -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($Expected -ne $Actual) {
      throw "Checksum mismatch for $Archive"
    }
    $ExtractDir = Join-Path $TmpDir 'extract'
    Expand-Archive -Path $ZipPath -DestinationPath $ExtractDir -Force
    $ExtractedExe = Join-Path $ExtractDir 'moshiro-agent.exe'
    if (-not (Test-Path $ExtractedExe)) {
      throw "moshiro-agent.exe not found in $Archive"
    }
    Copy-Item -Path $ExtractedExe -Destination $AgentExe -Force
    Write-Host "Installed $AgentExe"
  } finally {
    Remove-Item -Path $TmpDir -Recurse -Force -ErrorAction SilentlyContinue
  }
}

$ConfigPath = Join-Path $ConfigDir 'agent.json'
& $AgentExe -backend $Backend -enroll-token $Token -config $ConfigPath
if ($LASTEXITCODE -ne 0) {
  throw "Agent enrollment failed with exit code $LASTEXITCODE"
}
Write-Host "Start with: & '$AgentExe' -config '$ConfigPath'"
`, base, token, DefaultDownloadBase)
}
