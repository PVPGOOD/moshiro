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

const (
	DefaultDownloadBase = "https://github.com/PVPGOOD/moshiro/releases/latest/download"
	DefaultGitHubMirror = "https://gh.qwq.lu/"
)

func normalizeMirrorPrefix(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "none", "off", "false", "0":
		return ""
	}
	if !strings.HasPrefix(s, "https://") && !strings.HasPrefix(s, "http://") {
		s = "https://" + s
	}
	if !strings.HasSuffix(s, "/") {
		s += "/"
	}
	return s
}

func RenderShellScript(origin, token string) string {
	return RenderShellScriptWithMirror(origin, token, DefaultGitHubMirror)
}

func RenderShellScriptWithMirror(origin, token, githubMirror string) string {
	base := strings.TrimRight(strings.TrimSpace(origin), "/")
	mirror := normalizeMirrorPrefix(githubMirror)
	return fmt.Sprintf(`#!/bin/sh
set -eu

BACKEND="%s"
TOKEN="%s"
DOWNLOAD_BASE="${MOSHIRO_DOWNLOAD_BASE:-%s}"
DOWNLOAD_BASE="${DOWNLOAD_BASE%%/}"
GITHUB_MIRROR="${MOSHIRO_GITHUB_MIRROR:-%s}"
case "$(printf '%%s' "$GITHUB_MIRROR" | tr '[:upper:]' '[:lower:]')" in
  none|off|false|0) GITHUB_MIRROR="" ;;
esac
if [ -n "$GITHUB_MIRROR" ]; then
  case "$GITHUB_MIRROR" in
    http://*|https://*) ;;
    *) GITHUB_MIRROR="https://${GITHUB_MIRROR}" ;;
  esac
  case "$GITHUB_MIRROR" in
    */) ;;
    *) GITHUB_MIRROR="${GITHUB_MIRROR}/" ;;
  esac
fi

if [ "$(id -u)" -eq 0 ]; then
  INSTALL_DIR="${MOSHIRO_AGENT_DIR:-/usr/local/bin}"
  CONFIG_DIR="${MOSHIRO_CONFIG_DIR:-/etc/moshiro}"
  SERVICE_MODE="system"
else
  INSTALL_DIR="${MOSHIRO_AGENT_DIR:-${HOME}/.local/bin}"
  CONFIG_DIR="${MOSHIRO_CONFIG_DIR:-${HOME}/.config/moshiro}"
  SERVICE_MODE="user"
fi

echo "Moshiro Agent installer"
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) echo "Unsupported architecture: $ARCH" >&2; exit 1 ;;
esac

echo "Detected platform: ${OS}/${ARCH} (mode: ${SERVICE_MODE})"
mkdir -p "$INSTALL_DIR" "$CONFIG_DIR"

download_file() {
  url="$1"
  dest="$2"
  if curl -fsSL "$url" -o "$dest"; then
    return 0
  fi
  if [ -n "$GITHUB_MIRROR" ]; then
    case "$url" in
      https://github.com/*)
        echo "Direct download failed, retrying via mirror..."
        curl -fsSL "${GITHUB_MIRROR}${url}" -o "$dest"
        return $?
        ;;
    esac
  fi
  return 1
}

if [ ! -x "${INSTALL_DIR}/moshiro-agent" ] && [ "$OS" = "linux" ]; then
  ARCHIVE="moshiro-${OS}-${ARCH}.tar.gz"
  TMPDIR="$(mktemp -d)"
  trap 'rm -rf "$TMPDIR"' EXIT
  echo "Downloading ${ARCHIVE}..."
  download_file "${DOWNLOAD_BASE}/${ARCHIVE}" "${TMPDIR}/${ARCHIVE}"
  download_file "${DOWNLOAD_BASE}/SHA256SUMS" "${TMPDIR}/SHA256SUMS"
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
  ENTRY="$(tar -tzf "${TMPDIR}/${ARCHIVE}" | awk '$0 == "moshiro-agent" || $0 == "./moshiro-agent" {print $0; exit}')"
  if [ -z "$ENTRY" ]; then
    echo "moshiro-agent not found in ${ARCHIVE}" >&2
    exit 1
  fi
  tar -xzf "${TMPDIR}/${ARCHIVE}" -C "$TMPDIR" "$ENTRY"
  mv -f "${TMPDIR}/${ENTRY}" "${INSTALL_DIR}/moshiro-agent"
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

install_systemd_service() {
  if [ "${MOSHIRO_SKIP_SERVICE:-0}" = "1" ]; then
    return 1
  fi
  if ! command -v systemctl >/dev/null 2>&1; then
    return 1
  fi
  if [ "$SERVICE_MODE" = "system" ]; then
    if ! systemctl list-units >/dev/null 2>&1; then
      return 1
    fi
    UNIT_FILE="/etc/systemd/system/moshiro-agent.service"
    cat > "$UNIT_FILE" <<EOF
[Unit]
Description=Moshiro Agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=${INSTALL_DIR}/moshiro-agent -config ${CONFIG_DIR}/agent.json
Restart=always
RestartSec=5
Environment=MOSHIRO_SUPERVISED=1

[Install]
WantedBy=multi-user.target
EOF
    systemctl daemon-reload
    systemctl enable moshiro-agent.service >/dev/null
    systemctl restart moshiro-agent.service
    echo "Service started: moshiro-agent.service (system)"
    return 0
  fi

  if ! systemctl --user list-units >/dev/null 2>&1; then
    return 1
  fi
  UNIT_DIR="${HOME}/.config/systemd/user"
  mkdir -p "$UNIT_DIR"
  UNIT_FILE="${UNIT_DIR}/moshiro-agent.service"
  cat > "$UNIT_FILE" <<EOF
[Unit]
Description=Moshiro Agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=${INSTALL_DIR}/moshiro-agent -config ${CONFIG_DIR}/agent.json
Restart=always
RestartSec=5
Environment=HOME=${HOME}
Environment=MOSHIRO_SUPERVISED=1

[Install]
WantedBy=default.target
EOF
  systemctl --user daemon-reload
  systemctl --user enable moshiro-agent.service >/dev/null
  systemctl --user restart moshiro-agent.service
  echo "Service started: moshiro-agent.service (user)"
  if command -v loginctl >/dev/null 2>&1; then
    CURRENT_USER="$(id -un)"
    if loginctl enable-linger "$CURRENT_USER" >/dev/null 2>&1; then
      echo "Enabled lingering for ${CURRENT_USER}"
    else
      LINGER_STATE="$(loginctl show-user "$CURRENT_USER" -p Linger --value 2>/dev/null || true)"
      if [ "$LINGER_STATE" != "yes" ]; then
        echo "Note: keep service running after logout with: sudo loginctl enable-linger ${CURRENT_USER}"
      fi
    fi
  fi
  return 0
}

if ! install_systemd_service; then
  echo "Start with: ${INSTALL_DIR}/moshiro-agent -config \"${CONFIG_DIR}/agent.json\""
fi

PROBE_PORT="$(sed -n 's/.*"probe_port"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p' "${CONFIG_DIR}/agent.json" 2>/dev/null | head -n 1 || true)"
if [ -z "$PROBE_PORT" ]; then
  PROBE_PORT="19400"
fi
if command -v firewall-cmd >/dev/null 2>&1 && systemctl is-active --quiet firewalld 2>/dev/null; then
  if [ "$SERVICE_MODE" = "system" ]; then
    PORTS="$(firewall-cmd --list-ports 2>/dev/null || true)"
    case " $PORTS " in
      *" ${PROBE_PORT}/tcp "*|*" ${PROBE_PORT}/udp "*) ;;
      *) echo "Note: firewalld is active. Allow peer probe traffic with: firewall-cmd --permanent --add-port=${PROBE_PORT}/tcp --add-port=${PROBE_PORT}/udp && firewall-cmd --reload" ;;
    esac
  else
    echo "Note: firewalld is active. Ensure ${PROBE_PORT}/tcp and ${PROBE_PORT}/udp are allowed: sudo firewall-cmd --permanent --add-port=${PROBE_PORT}/tcp --add-port=${PROBE_PORT}/udp && sudo firewall-cmd --reload"
  fi
elif command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q "Status: active"; then
  echo "Note: ufw is active. Ensure ${PROBE_PORT}/tcp and ${PROBE_PORT}/udp are allowed: sudo ufw allow ${PROBE_PORT}/tcp && sudo ufw allow ${PROBE_PORT}/udp"
fi
`, base, token, DefaultDownloadBase, mirror)
}

func RenderPowerShellScript(origin, token string) string {
	return RenderPowerShellScriptWithMirror(origin, token, DefaultGitHubMirror)
}

func RenderPowerShellScriptWithMirror(origin, token, githubMirror string) string {
	base := strings.TrimRight(strings.TrimSpace(origin), "/")
	mirror := normalizeMirrorPrefix(githubMirror)
	return fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$Backend = '%s'
$Token = '%s'
$InstallDir = if ($env:MOSHIRO_AGENT_DIR) { $env:MOSHIRO_AGENT_DIR } else { Join-Path $env:ProgramData 'Moshiro' }
$ConfigDir = if ($env:MOSHIRO_CONFIG_DIR) { $env:MOSHIRO_CONFIG_DIR } else { $InstallDir }
$DownloadBase = if ($env:MOSHIRO_DOWNLOAD_BASE) { $env:MOSHIRO_DOWNLOAD_BASE.TrimEnd('/') } else { '%s' }
$GitHubMirror = if ($env:MOSHIRO_GITHUB_MIRROR) { $env:MOSHIRO_GITHUB_MIRROR } else { '%s' }
if ($GitHubMirror -match '^(none|off|false|0)$') { $GitHubMirror = '' }
if ($GitHubMirror) {
  if ($GitHubMirror -notmatch '^https?://') { $GitHubMirror = "https://$GitHubMirror" }
  if (-not $GitHubMirror.EndsWith('/')) { $GitHubMirror = "$GitHubMirror/" }
}
New-Item -ItemType Directory -Force -Path $InstallDir, $ConfigDir | Out-Null

function Download-MoshiroFile([string]$Url, [string]$Dest) {
  try {
    Invoke-WebRequest -Uri $Url -OutFile $Dest -UseBasicParsing
  } catch {
    if ($GitHubMirror -and $Url.StartsWith('https://github.com/')) {
      Write-Host "Direct download failed, retrying via mirror..."
      Invoke-WebRequest -Uri "$GitHubMirror$Url" -OutFile $Dest -UseBasicParsing
    } else {
      throw
    }
  }
}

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
    Download-MoshiroFile "$DownloadBase/$Archive" $ZipPath
    Download-MoshiroFile "$DownloadBase/SHA256SUMS" $SumsPath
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
`, base, token, DefaultDownloadBase, mirror)
}
