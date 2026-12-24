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

func RenderShellScript(origin, token string) string {
	base := strings.TrimRight(strings.TrimSpace(origin), "/")
	return fmt.Sprintf(`#!/bin/sh
set -eu

BACKEND="%s"
TOKEN="%s"
INSTALL_DIR="${MOSHIRO_AGENT_DIR:-/usr/local/bin}"
CONFIG_DIR="${MOSHIRO_CONFIG_DIR:-/etc/moshiro}"

echo "Moshiro Agent installer"
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) echo "Unsupported architecture: $ARCH" >&2; exit 1 ;;
esac

echo "Detected platform: ${OS}/${ARCH}"
mkdir -p "$CONFIG_DIR"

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
`, base, token)
}

func RenderPowerShellScript(origin, token string) string {
	base := strings.TrimRight(strings.TrimSpace(origin), "/")
	return fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$Backend = '%s'
$Token = '%s'
$ConfigDir = Join-Path $env:ProgramData 'Moshiro'
New-Item -ItemType Directory -Force -Path $ConfigDir | Out-Null

$Arch = if ([Environment]::Is64BitOperatingSystem) {
  if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
} else {
  throw 'Unsupported architecture'
}

$Body = @{ token = $Token; os = 'windows'; arch = $Arch } | ConvertTo-Json
$Resp = Invoke-RestMethod -Method Post -Uri "$Backend/api/v1/agent/enroll" -ContentType 'application/json' -Body $Body
$ConfigPath = Join-Path $ConfigDir 'agent.json'
$Resp | ConvertTo-Json -Depth 5 | Set-Content -Path $ConfigPath -Encoding UTF8
Write-Host "Node enrolled. Config saved to $ConfigPath"
`, base, token)
}
