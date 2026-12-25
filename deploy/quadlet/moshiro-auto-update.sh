#!/bin/sh
# Moshiro Podman Quadlet host auto-update entrypoint.
# Prefers python3 (moshiro-auto-update.py) for real-time PTY byte progress;
# automatically falls back to pure POSIX sh when python3 is unavailable.

set -u

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
if command -v python3 >/dev/null 2>&1 && [ -f "$SCRIPT_DIR/moshiro-auto-update.py" ]; then
  exec python3 "$SCRIPT_DIR/moshiro-auto-update.py"
fi

# --- Pure POSIX sh fallback (no python3 required) ---

DATA_DIR="${MOSHIRO_DATA_DIR:-}"
if [ -z "$DATA_DIR" ]; then
  DATA_DIR=$(podman volume inspect moshiro-data --format '{{.Mountpoint}}' 2>/dev/null || true)
fi
if [ -z "$DATA_DIR" ]; then
  DATA_DIR="$HOME/.local/share/containers/storage/volumes/moshiro-data/_data"
fi

TRIGGER_FILE=".podman-update-trigger"
CANCEL_FILE=".podman-update-cancel"
STATUS_FILE=".podman-update-status.json"
ROLLBACK_FILE=".podman-rollback.json"
POLICY_FILE=".podman-update-policy.json"
LOG_FILE=".podman-update.log"
DEFAULT_MIRROR="docker.qwq.lu"
TIMEOUT_SEC=600
START_EPOCH=$(date +%s)
DEADLINE_EPOCH=$((START_EPOCH + TIMEOUT_SEC))
LOCK_FILE="${XDG_RUNTIME_DIR:-/tmp}/moshiro-auto-update-$(id -u).lock"

if command -v flock >/dev/null 2>&1; then
  exec 9>"$LOCK_FILE"
  flock 9
fi

iso_utc() {
  date -u +"%Y-%m-%dT%H:%M:%SZ"
}

json_escape() {
  printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g' | tr '\r\n' '  '
}

write_volume_file() {
  rel="$1"
  if [ "$(id -u)" -ne 0 ]; then
    podman unshare /bin/sh -c 'd="$1"; f="$2"; owner=$(stat -c "%u:%g" "$d"); tmp="$d/.tmp.$$"; cat > "$tmp" && chown "$owner" "$tmp" && chmod 0644 "$tmp" && mv -f "$tmp" "$d/$f"' _ "$DATA_DIR" "$rel"
  else
    owner=$(stat -c "%u:%g" "$DATA_DIR")
    tmp="$DATA_DIR/.tmp.$$"
    cat > "$tmp" && chown "$owner" "$tmp" && chmod 0644 "$tmp" && mv -f "$tmp" "$DATA_DIR/$rel"
  fi
}

remove_volume_file() {
  rel="$1"
  if [ "$(id -u)" -ne 0 ]; then
    podman unshare /bin/sh -c 'rm -f "$1"' _ "$DATA_DIR/$rel" >/dev/null 2>&1 || true
  else
    rm -f "$DATA_DIR/$rel" >/dev/null 2>&1 || true
  fi
}

LOG_BUF=$(mktemp)
trap 'rm -f "$LOG_BUF"' EXIT
if [ -r "$DATA_DIR/$LOG_FILE" ]; then
  tail -n 200 "$DATA_DIR/$LOG_FILE" > "$LOG_BUF" 2>/dev/null || true
fi

log_line() {
  lvl="$1"
  msg="$2"
  line="[$(iso_utc)] [host] [$lvl] $msg"
  printf '%s\n' "$line" | tee -a "$LOG_BUF"
}

flush_logs() {
  tail -n 300 "$LOG_BUF" | write_volume_file "$LOG_FILE" >/dev/null 2>&1 || true
}

read_json_field() {
  file="$1"
  key="$2"
  [ -r "$file" ] || return 0
  sed -n "s/.*\"$key\"[[:space:]]*:[[:space:]]*\"\([^\"]*\)\".*/\1/p" "$file" | head -n 1
}

FROM_VERSION=$(read_json_field "$DATA_DIR/$TRIGGER_FILE" "from_version")
TARGET_VERSION=$(read_json_field "$DATA_DIR/$TRIGGER_FILE" "target_version")
ACTION=$(read_json_field "$DATA_DIR/$TRIGGER_FILE" "action")
[ -z "$ACTION" ] && ACTION="apply"
PULL_POLICY=$(read_json_field "$DATA_DIR/$TRIGGER_FILE" "pull_policy")
[ -z "$PULL_POLICY" ] && PULL_POLICY=$(read_json_field "$DATA_DIR/$POLICY_FILE" "policy")
[ -z "$PULL_POLICY" ] && PULL_POLICY="${MOSHIRO_CONTAINER_PULL_POLICY:-mirror}"
IMAGE_MIRROR=$(read_json_field "$DATA_DIR/$TRIGGER_FILE" "image_mirror")
[ -z "$IMAGE_MIRROR" ] && IMAGE_MIRROR=$(read_json_field "$DATA_DIR/$POLICY_FILE" "mirror")
[ -z "$IMAGE_MIRROR" ] && IMAGE_MIRROR="${MOSHIRO_CONTAINER_MIRROR:-$DEFAULT_MIRROR}"
IMAGE_MIRROR=$(printf '%s' "$IMAGE_MIRROR" | sed 's#^https\?://##; s#/*$##')
case "$IMAGE_MIRROR" in
  off|none|disabled) IMAGE_MIRROR="" ;;
esac
TRIGGERED_AT=$(read_json_field "$DATA_DIR/$TRIGGER_FILE" "triggered_at")
[ -z "$TRIGGERED_AT" ] && TRIGGERED_AT=$(iso_utc)
DEADLINE_AT=$(read_json_field "$DATA_DIR/$TRIGGER_FILE" "deadline_at")
[ -z "$DEADLINE_AT" ] && DEADLINE_AT=$(date -u -d "@$DEADLINE_EPOCH" +"%Y-%m-%dT%H:%M:%SZ" 2>/dev/null || iso_utc)

write_status() {
  st="$1"
  phase="$2"
  msg=$(json_escape "$3")
  prog="$4"
  has_bk="$5"
  rb="$6"
  printf '{"state":"%s","phase":"%s","message":"%s","progress":%s,"from_version":"%s","target_version":"%s","triggered_at":"%s","deadline_at":"%s","updated_at":"%s","has_backup":%s,"rolled_back":%s}\n' \
    "$st" "$phase" "$msg" "$prog" \
    "$(json_escape "$FROM_VERSION")" "$(json_escape "$TARGET_VERSION")" \
    "$(json_escape "$TRIGGERED_AT")" "$(json_escape "$DEADLINE_AT")" \
    "$(iso_utc)" "$has_bk" "$rb" | write_volume_file "$STATUS_FILE"
}

check_cancelled() {
  if [ -f "$DATA_DIR/$CANCEL_FILE" ]; then
    if [ ! -f "$DATA_DIR/$TRIGGER_FILE" ] || [ ! "$DATA_DIR/$TRIGGER_FILE" -nt "$DATA_DIR/$CANCEL_FILE" ]; then
      return 0
    fi
  fi
  return 1
}

check_timeout() {
  now_s=$(date +%s)
  [ "$now_s" -ge "$DEADLINE_EPOCH" ]
}

run_with_timeout() {
  now_s=$(date +%s)
  rem=$((DEADLINE_EPOCH - now_s))
  [ "$rem" -le 0 ] && return 124
  if command -v timeout >/dev/null 2>&1; then
    timeout "$rem" "$@"
  else
    "$@"
  fi
}

log_line "INFO" "未检测到 python3，使用 POSIX sh 兜底模式执行容器更新（action=$ACTION）"

if check_cancelled; then
  log_line "INFO" "检测到取消标记，跳过本次容器更新"
  remove_volume_file "$TRIGGER_FILE"
  write_status "cancelled" "cancelled" "已取消容器更新" 0 false false
  flush_logs
  exit 0
fi

# Discover Moshiro Quadlet units (name|unit|image|image_id)
UNITS_TMP=$(mktemp)
trap 'rm -f "$LOG_BUF" "$UNITS_TMP"' EXIT
podman ps -a --format '{{.Names}}|{{index .Labels "PODMAN_SYSTEMD_UNIT"}}|{{.Image}}|{{.ImageID}}|{{index .Labels "io.containers.autoupdate"}}' 2>/dev/null | \
  while IFS='|' read -r cname unit img imgid policy; do
    case "$cname:$unit" in
      moshiro*:*|*:moshiro*)
        if [ -n "$unit" ] && [ -n "$img" ] && { [ "$policy" = "registry" ] || [ "$policy" = "local" ]; }; then
          printf '%s|%s|%s|%s\n' "$cname" "$unit" "$img" "$imgid"
        fi
        ;;
    esac
  done > "$UNITS_TMP"

if [ ! -s "$UNITS_TMP" ]; then
  log_line "ERROR" "未发现启用 AutoUpdate 的 Moshiro 容器单元"
  remove_volume_file "$TRIGGER_FILE"
  write_status "failed" "failed" "未发现启用 AutoUpdate 的 Moshiro 容器单元" 0 false false
  flush_logs
  exit 1
fi

rollback_all() {
  rb_ok=true
  while IFS='|' read -r cname unit img _imgid; do
    tag="localhost/moshiro-rollback-$cname:prev"
    if podman image exists "$tag" 2>/dev/null; then
      log_line "WARN" "回退镜像 $img <- $tag 并重启 $unit"
      if ! podman tag "$tag" "$img" 2>>"$LOG_BUF"; then
        rb_ok=false
        continue
      fi
      if ! systemctl --user restart "$unit" 2>>"$LOG_BUF"; then
        rb_ok=false
      fi
    fi
  done < "$UNITS_TMP"
  [ "$rb_ok" = "true" ]
}

if [ "$ACTION" = "rollback" ]; then
  write_status "rolling_back" "rollback" "宿主机正在恢复上一版本镜像并重启容器" 35 true false
  flush_logs
  if rollback_all; then
    remove_volume_file "$TRIGGER_FILE"
    remove_volume_file "$CANCEL_FILE"
    log_line "INFO" "容器已回滚到上一版本"
    write_status "succeeded" "completed" "容器已回滚到上一版本" 100 true true
    flush_logs
    exit 0
  else
    remove_volume_file "$TRIGGER_FILE"
    log_line "ERROR" "容器回滚失败，请查看日志"
    write_status "failed" "failed" "容器回滚失败，请查看更新日志" 0 true false
    flush_logs
    exit 1
  fi
fi

# Backup current image tags before pulling.
while IFS='|' read -r cname _unit _img imgid; do
  if [ -n "$imgid" ]; then
    podman tag "$imgid" "localhost/moshiro-rollback-$cname:prev" >/dev/null 2>&1 || true
  fi
done < "$UNITS_TMP"
printf '{"has_backup":true,"previous_version":"%s","updated_at":"%s"}\n' "$(json_escape "$FROM_VERSION")" "$(iso_utc)" | write_volume_file "$ROLLBACK_FILE"
write_status "applying" "pulling" "宿主机已接管，正在拉取最新镜像" 10 true false
flush_logs

UPDATED_TMP=$(mktemp)
trap 'rm -f "$LOG_BUF" "$UNITS_TMP" "$UPDATED_TMP"' EXIT
TOTAL=$(wc -l < "$UNITS_TMP" | tr -d ' ')
IDX=0
FAILED_MSG=""

while IFS='|' read -r cname unit img imgid; do
  IDX=$((IDX + 1))
  if check_cancelled; then
    log_line "WARN" "更新已取消"
    remove_volume_file "$TRIGGER_FILE"
    write_status "cancelled" "cancelled" "已取消容器更新" 0 true false
    flush_logs
    exit 0
  fi
  if check_timeout; then
    FAILED_MSG="容器更新超过 10 分钟未完成，已自动取消触发"
    break
  fi

  pct=$((10 + (IDX * 65 / TOTAL)))
  write_status "applying" "pulling" "正在拉取镜像 $img" "$pct" true false
  pull_ok=false
  mirror_ref=""
  if [ -n "$IMAGE_MIRROR" ]; then
    mirror_ref="$IMAGE_MIRROR/$img"
  fi
  case "$PULL_POLICY" in
    direct) candidates="$img" ;;
    mirror) candidates="${mirror_ref:+$mirror_ref }$img" ;;
    *) candidates="$img${mirror_ref:+ $mirror_ref}" ;;
  esac

  for cand in $candidates; do
    log_line "INFO" "拉取镜像 $cand"
    for attempt in 1 2; do
      if run_with_timeout podman pull "$cand" >>"$LOG_BUF" 2>&1; then
        if [ "$cand" != "$img" ]; then
          if podman tag "$cand" "$img" >>"$LOG_BUF" 2>&1; then
            log_line "INFO" "已通过镜像源拉取并映射 $cand -> $img"
            pull_ok=true
          fi
        else
          pull_ok=true
        fi
        break
      fi
      rc=$?
      if [ "$rc" -eq 124 ] || check_timeout; then
        FAILED_MSG="拉取镜像 $cand 超过 10 分钟超时"
        break
      fi
      log_line "WARN" "拉取镜像 $cand 第 $attempt 次失败（退出码 $rc）"
      sleep $((attempt * 2))
    done
    [ "$pull_ok" = "true" ] && break
    [ -n "$FAILED_MSG" ] && break
    log_line "WARN" "尝试切换兜底镜像源继续拉取 $img"
  done
  if [ "$pull_ok" != "true" ]; then
    [ -z "$FAILED_MSG" ] && FAILED_MSG="拉取镜像 $img 失败"
    break
  fi
  new_id=$(podman image inspect "$img" --format '{{.Id}}' 2>/dev/null || true)
  if [ -n "$new_id" ] && [ "$new_id" != "$imgid" ]; then
    printf '%s|%s|%s|%s\n' "$cname" "$unit" "$img" "$imgid" >> "$UPDATED_TMP"
    log_line "INFO" "$cname 发现新镜像"
  else
    log_line "INFO" "$cname 镜像 digest 未变化"
  fi
  flush_logs
done < "$UNITS_TMP"

if [ -n "$FAILED_MSG" ]; then
  log_line "ERROR" "$FAILED_MSG"
  remove_volume_file "$TRIGGER_FILE"
  write_status "failed" "failed" "$FAILED_MSG" 0 true false
  flush_logs
  exit 1
fi

if [ ! -s "$UPDATED_TMP" ]; then
  msg="镜像仓库尚未同步到新版本（当前镜像已是最新 digest），请稍后重试"
  log_line "WARN" "$msg"
  remove_volume_file "$TRIGGER_FILE"
  write_status "failed" "unchanged" "$msg" 0 true false
  flush_logs
  exit 1
fi

write_status "applying" "restarting" "镜像拉取完成，正在重启容器服务" 85 true false
flush_logs

while IFS='|' read -r cname unit img _imgid; do
  if check_timeout; then
    FAILED_MSG="容器重启超过 10 分钟超时"
    break
  fi
  log_line "INFO" "重启服务单元 $unit"
  if ! run_with_timeout systemctl --user restart "$unit" >>"$LOG_BUF" 2>&1; then
    FAILED_MSG="重启 $unit 失败"
    break
  fi
  sleep 5
  if [ "$(systemctl --user is-active "$unit" 2>/dev/null || true)" != "active" ]; then
    FAILED_MSG="服务 $unit 启动后异常退出"
    break
  fi
done < "$UPDATED_TMP"

if [ -n "$FAILED_MSG" ]; then
  log_line "ERROR" "$FAILED_MSG，开始强制回退上一版本"
  remove_volume_file "$TRIGGER_FILE"
  write_status "rolling_back" "rollback" "更新异常，正在强制回退至上一版本镜像" 0 true false
  if rollback_all; then
    log_line "WARN" "已强制回退至上一版本镜像"
    write_status "failed" "failed" "$FAILED_MSG（已强制回退至上一版本）" 0 true true
  else
    log_line "ERROR" "强制回退上一版本失败"
    write_status "failed" "failed" "$FAILED_MSG（自动回退失败，请检查日志）" 0 true false
  fi
  flush_logs
  exit 1
fi

remove_volume_file "$TRIGGER_FILE"
remove_volume_file "$CANCEL_FILE"
log_line "INFO" "容器更新已完成"
write_status "succeeded" "completed" "容器更新已完成" 100 true false
flush_logs
exit 0
