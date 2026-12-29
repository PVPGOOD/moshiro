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

# Moshiro Agent idempotent 4-stage installer:
#   1) preflight & repair  2) fetch & atomic replace  3) enroll/config  4) service & health verify

BACKEND="%s"
TOKEN="%s"
DOWNLOAD_BASE="${MOSHIRO_DOWNLOAD_BASE:-%s}"
DOWNLOAD_BASE="${DOWNLOAD_BASE%%/}"
RELEASE_API_URL="${MOSHIRO_RELEASE_API_URL:-https://api.github.com/repos/PVPGOOD/moshiro/releases/latest}"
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

BIN_PATH="${INSTALL_DIR}/moshiro-agent"
BAK_PATH="${INSTALL_DIR}/moshiro-agent.bak"
CONFIG_PATH="${CONFIG_DIR}/agent.json"
TMPDIR=""
LAST_STAGE="preflight"
FAIL_KIND="failed"
FAIL_REASON=""
REPORTED_TERMINAL=0

json_escape() {
  printf '%%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g' | tr '\n\r\t' '   '
}

report_step() {
  step="$1"
  prog="$2"
  msg="$3"
  err="${4:-}"
  case "$step" in
    healthy|failed|env_error|rolled_back|timeout) REPORTED_TERMINAL=1 ;;
  esac
  if command -v curl >/dev/null 2>&1; then
    esc_msg="$(json_escape "$msg")"
    esc_err="$(json_escape "$err")"
    curl -fsS --max-time 3 -X POST "${BACKEND}/api/v1/agent/install/${TOKEN}/status" \
      -H 'Content-Type: application/json' \
      -d "{\"step\":\"${step}\",\"progress\":${prog},\"message\":\"${esc_msg}\",\"error\":\"${esc_err}\"}" >/dev/null 2>&1 || true
  fi
}

fail_install() {
  FAIL_KIND="$1"
  FAIL_REASON="$2"
  echo "$FAIL_REASON" >&2
  report_step "$FAIL_KIND" 0 "$FAIL_REASON" "$FAIL_REASON"
  exit 1
}

cleanup() {
  rc=$?
  if [ "$rc" -ne 0 ] && [ "$REPORTED_TERMINAL" -eq 0 ]; then
    reason="${FAIL_REASON:-step ${LAST_STAGE} exited with code ${rc}}"
    report_step "$FAIL_KIND" 0 "$reason" "$reason"
  fi
  if [ -n "$TMPDIR" ] && [ -d "$TMPDIR" ]; then
    rm -rf "$TMPDIR"
  fi
}
trap cleanup EXIT

download_file() {
  url="$1"
  dest="$2"
  if curl -fsSL "$url" -o "$dest"; then
    return 0
  fi
  if [ -n "$GITHUB_MIRROR" ]; then
    case "$url" in
      https://github.com/*|https://api.github.com/*)
        echo "Direct download failed, retrying via mirror..."
        curl -fsSL "${GITHUB_MIRROR}${url}" -o "$dest"
        return $?
        ;;
    esac
  fi
  return 1
}

detect_local_version() {
  if [ ! -x "$BIN_PATH" ]; then
    return 0
  fi
  ver="$("$BIN_PATH" -version 2>/dev/null | head -n 1 | tr -d '\r' || true)"
  case "$ver" in
    v[0-9]*)
      printf '%%s' "$ver"
      return 0
      ;;
  esac
  # Fallback for older binaries without -version flag.
  hdr="$("$BIN_PATH" -h 2>&1 || true)"
  printf '%%s\n' "$hdr" | sed -n 's/.*moshiro-agent \(v[0-9][0-9A-Za-z._-]*\).*/\1/p' | head -n 1 || true
}

detect_latest_version() {
  tag=""
  api_json="$(curl -fsSL --max-time 8 "$RELEASE_API_URL" 2>/dev/null || true)"
  if [ -z "$api_json" ] && [ -n "$GITHUB_MIRROR" ]; then
    api_json="$(curl -fsSL --max-time 8 "${GITHUB_MIRROR}${RELEASE_API_URL}" 2>/dev/null || true)"
  fi
  if [ -n "$api_json" ]; then
    tag="$(printf '%%s' "$api_json" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1 || true)"
  fi
  printf '%%s' "$tag"
}

echo "Moshiro Agent installer"
echo "[1/4] Preflight & environment check"
LAST_STAGE="preflight"
report_step "preflight" 10 "正在检查运行环境与依赖"

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) fail_install "env_error" "不支持的架构: ${ARCH}" ;;
esac

for dep in curl tar awk; do
  if ! command -v "$dep" >/dev/null 2>&1; then
    fail_install "env_error" "缺少必要依赖: ${dep}"
  fi
done
if ! command -v sha256sum >/dev/null 2>&1 && ! command -v shasum >/dev/null 2>&1; then
  fail_install "env_error" "缺少校验工具: sha256sum 或 shasum"
fi

echo "Detected platform: ${OS}/${ARCH} (mode: ${SERVICE_MODE})"
if ! mkdir -p "$INSTALL_DIR" "$CONFIG_DIR" 2>/dev/null; then
  fail_install "env_error" "目录无写权限: ${INSTALL_DIR} 或 ${CONFIG_DIR}"
fi

LOCAL_VERSION="$(detect_local_version)"
TARGET_VERSION=""
NEED_BINARY=0
BACKUP_CREATED=0

if [ "${MOSHIRO_FORCE_DOWNLOAD:-0}" = "1" ]; then
  NEED_BINARY=1
elif [ "$OS" = "linux" ]; then
  if [ ! -x "$BIN_PATH" ]; then
    NEED_BINARY=1
  else
    TARGET_VERSION="$(detect_latest_version)"
    if [ -n "$TARGET_VERSION" ] && [ "$LOCAL_VERSION" != "$TARGET_VERSION" ]; then
      echo "Existing version '${LOCAL_VERSION:-unknown}' differs from target '${TARGET_VERSION}', upgrading..."
      NEED_BINARY=1
    else
      echo "Existing binary ok (${LOCAL_VERSION:-unknown})"
    fi
  fi
fi

# Warn if another moshiro-agent process is running outside systemd.
if command -v pgrep >/dev/null 2>&1 && command -v systemctl >/dev/null 2>&1; then
  STRAY_COUNT="$(pgrep -x moshiro-agent 2>/dev/null | wc -l | tr -d ' ' || echo 0)"
  if [ "$STRAY_COUNT" -gt 1 ]; then
    echo "Warning: detected ${STRAY_COUNT} running moshiro-agent processes; systemd restart will consolidate managed service."
  fi
fi

echo "[2/4] Binary fetch & atomic install"
if [ "$NEED_BINARY" -eq 1 ] && [ "$OS" = "linux" ]; then
  LAST_STAGE="downloading"
  report_step "downloading" 30 "正在下载与校验 ${OS}/${ARCH} 发行包"
  ARCHIVE="moshiro-${OS}-${ARCH}.tar.gz"
  TMPDIR="$(mktemp -d)"
  echo "Downloading ${ARCHIVE}..."
  if ! download_file "${DOWNLOAD_BASE}/${ARCHIVE}" "${TMPDIR}/${ARCHIVE}"; then
    fail_install "failed" "下载发行包失败: ${ARCHIVE}"
  fi
  if ! download_file "${DOWNLOAD_BASE}/SHA256SUMS" "${TMPDIR}/SHA256SUMS"; then
    fail_install "failed" "下载校验文件 SHA256SUMS 失败"
  fi
  EXPECTED="$(awk -v name="$ARCHIVE" '$2 == name || $2 == "*" name {print $1; exit}' "${TMPDIR}/SHA256SUMS")"
  if [ -z "$EXPECTED" ]; then
    fail_install "failed" "SHA256SUMS 中未找到 ${ARCHIVE} 校验项"
  fi
  if command -v sha256sum >/dev/null 2>&1; then
    ACTUAL="$(sha256sum "${TMPDIR}/${ARCHIVE}" | awk '{print $1}')"
  else
    ACTUAL="$(shasum -a 256 "${TMPDIR}/${ARCHIVE}" | awk '{print $1}')"
  fi
  if [ "$EXPECTED" != "$ACTUAL" ]; then
    fail_install "failed" "SHA256 校验不匹配: ${ARCHIVE}"
  fi
  ENTRY="$(tar -tzf "${TMPDIR}/${ARCHIVE}" | awk '$0 == "moshiro-agent" || $0 == "./moshiro-agent" {print $0; exit}')"
  if [ -z "$ENTRY" ]; then
    fail_install "failed" "压缩包内未找到 moshiro-agent"
  fi
  LAST_STAGE="installing"
  report_step "installing" 60 "正在备份并原子安装 moshiro-agent"
  tar -xzf "${TMPDIR}/${ARCHIVE}" -C "$TMPDIR" "$ENTRY"
  if [ -f "$BIN_PATH" ]; then
    cp -f "$BIN_PATH" "$BAK_PATH"
    BACKUP_CREATED=1
  fi
  STAGE_BIN="${INSTALL_DIR}/.moshiro-agent.new.$$"
  cp -f "${TMPDIR}/${ENTRY}" "$STAGE_BIN"
  chmod 0755 "$STAGE_BIN"
  mv -f "$STAGE_BIN" "$BIN_PATH"
  echo "Installed ${BIN_PATH}"
else
  echo "Skipping download."
fi

echo "[3/4] Node enrollment & config"
LAST_STAGE="enrolling"
report_step "enrolling" 75 "正在认领节点并写入配置"
if [ -x "$BIN_PATH" ]; then
  if ! "$BIN_PATH" -backend "$BACKEND" -enroll-token "$TOKEN" -config "$CONFIG_PATH"; then
    fail_install "failed" "节点认领失败（令牌可能已过期或网络不可达）"
  fi
else
  RESP="$(curl -fsSL -X POST "${BACKEND}/api/v1/agent/enroll" \
    -H 'Content-Type: application/json' \
    -d "{\"token\":\"${TOKEN}\",\"os\":\"${OS}\",\"arch\":\"${ARCH}\"}")" || fail_install "failed" "接口认领请求失败"
  umask 077
  STAGE_CFG="${CONFIG_PATH}.tmp.$$"
  printf '%%s\n' "$RESP" > "$STAGE_CFG"
  mv -f "$STAGE_CFG" "$CONFIG_PATH"
  echo "Node enrolled. Config saved to ${CONFIG_PATH}"
fi

echo "[4/4] Service setup & health check"
LAST_STAGE="starting"
report_step "starting" 90 "正在注册并启动 systemd 服务"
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
ExecStart=${BIN_PATH} -config ${CONFIG_PATH}
ExecReload=/bin/kill -HUP $MAINPID
Restart=always
RestartSec=5
Environment=MOSHIRO_SUPERVISED=1

[Install]
WantedBy=multi-user.target
EOF
    systemctl daemon-reload
    systemctl enable moshiro-agent.service >/dev/null
    systemctl restart moshiro-agent.service
    sleep 3
    if ! systemctl is-active --quiet moshiro-agent.service; then
      if [ "$BACKUP_CREATED" -eq 1 ] && [ -f "$BAK_PATH" ]; then
        echo "New binary failed health check, rolling back to previous backup..." >&2
        mv -f "$BAK_PATH" "$BIN_PATH"
        systemctl restart moshiro-agent.service || true
        report_step "rolled_back" 0 "启动自检失败，已回滚旧版本" "systemd 服务未能保持 active，已恢复 moshiro-agent.bak"
      else
        report_step "failed" 0 "服务启动自检失败" "systemd system 服务未保持 active，请检查 journalctl -u moshiro-agent.service"
      fi
      echo "Service failed to start; check: journalctl -u moshiro-agent.service -n 50" >&2
      exit 1
    fi
    report_step "healthy" 100 "服务已启动并通过健康检查" ""
    echo "Service healthy: moshiro-agent.service (system)"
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
ExecStart=${BIN_PATH} -config ${CONFIG_PATH}
ExecReload=/bin/kill -HUP $MAINPID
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
  sleep 3
  if ! systemctl --user is-active --quiet moshiro-agent.service; then
    if [ "$BACKUP_CREATED" -eq 1 ] && [ -f "$BAK_PATH" ]; then
      echo "New binary failed health check, rolling back to previous backup..." >&2
      mv -f "$BAK_PATH" "$BIN_PATH"
      systemctl --user restart moshiro-agent.service || true
      report_step "rolled_back" 0 "启动自检失败，已回滚旧版本" "systemd user 服务未能保持 active，已恢复 moshiro-agent.bak"
    else
      report_step "failed" 0 "服务启动自检失败" "systemd user 服务未保持 active，请检查 journalctl --user -u moshiro-agent.service"
    fi
    echo "Service failed to start; check: journalctl --user -u moshiro-agent.service -n 50" >&2
    exit 1
  fi
  report_step "healthy" 100 "服务已启动并通过健康检查" ""
  echo "Service healthy: moshiro-agent.service (user)"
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
  echo "Start with: ${BIN_PATH} -config \"${CONFIG_PATH}\""
fi

if [ "$SERVICE_MODE" = "system" ] && [ "$(id -u)" = "0" ]; then
  echo "Ops mode: running as root (direct mode). No moshiro-ops-helper needed."
  echo "Quick CLI: moshiro-agent health | status | config | reload | ssh on|off | ops status"
else
  if [ -x /usr/local/sbin/moshiro-ops-helper ]; then
    echo "Ops mode: non-root with moshiro-ops-helper detected (sudo_helper)."
  else
    echo "Ops mode: non-root (rootless). Install /usr/local/sbin/moshiro-ops-helper + sudoers once as root if you want MCP pkg upgrades or host reboot."
  fi
  echo "Quick CLI: moshiro-agent health | status | config | reload | ssh on|off | ops status"
fi

PROBE_PORT="$(sed -n 's/.*"probe_port"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p' "$CONFIG_PATH" 2>/dev/null | head -n 1 || true)"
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
