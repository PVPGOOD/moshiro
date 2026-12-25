#!/usr/bin/env python3
"""Moshiro Podman Quadlet host auto-update runner.

Features:
- Rootless-safe atomic volume I/O via `podman unshare` (zero Permission denied).
- Real-time image pull download progress via PTY (`Copying blob ... done / total`).
- Single-instance mutex (`flock`) preventing races with timers or double triggers.
- Hard 10-minute deadline + user cancel detection (`.podman-update-cancel`).
- Automatic rollback to previous tagged image on failure, timeout, or unhealthy boot.
- Structured log persistence back into `/data/.podman-update.log` for Backend & MCP diagnostics.
"""

from __future__ import annotations

import datetime as dt
import errno
import fcntl
import json
import os
import pty
import re
import select
import signal
import subprocess
import sys
import time
from typing import Any

TRIGGER_FILE = ".podman-update-trigger"
CANCEL_FILE = ".podman-update-cancel"
STATUS_FILE = ".podman-update-status.json"
ROLLBACK_FILE = ".podman-rollback.json"
POLICY_FILE = ".podman-update-policy.json"
LOG_FILE = ".podman-update.log"

DEFAULT_TIMEOUT_SEC = 600
DEFAULT_IMAGE_MIRROR = "docker.qwq.lu"
MAX_LOG_BYTES = 128 * 1024
PULL_RETRIES = 2
HEALTH_VERIFY_SEC = 10

ANSI_RE = re.compile(r"\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07]*\x07")
BLOB_PROGRESS_RE = re.compile(
    r"Copying blob\s+(?:sha256:)?([0-9a-f]{8,64}).*?"
    r"([0-9]+(?:\.[0-9]+)?)\s*([KMGTP]?i?B)\s*/\s*"
    r"([0-9]+(?:\.[0-9]+)?)\s*([KMGTP]?i?B)",
    re.IGNORECASE,
)
BLOB_DONE_RE = re.compile(
    r"Copying blob\s+(?:sha256:)?([0-9a-f]{8,64}).*?(?:done|skipped)",
    re.IGNORECASE,
)
BLOB_PLAIN_RE = re.compile(
    r"Copying blob\s+(?:sha256:)?([0-9a-f]{8,64})",
    re.IGNORECASE,
)

UNIT_MULTIPLIERS = {
    "b": 1,
    "kb": 1000,
    "kib": 1024,
    "mb": 1000**2,
    "mib": 1024**2,
    "gb": 1000**3,
    "gib": 1024**3,
    "tb": 1000**4,
    "tib": 1024**4,
}


def utc_now() -> dt.datetime:
    return dt.datetime.now(dt.timezone.utc)


def iso_utc(ts: dt.datetime | None = None) -> str:
    return (ts or utc_now()).strftime("%Y-%m-%dT%H:%M:%SZ")


def parse_iso(raw: str | None) -> dt.datetime | None:
    if not raw:
        return None
    s = raw.strip()
    if not s:
        return None
    if s.endswith("Z"):
        s = s[:-1] + "+00:00"
    try:
        parsed = dt.datetime.fromisoformat(s)
        if parsed.tzinfo is None:
            parsed = parsed.replace(tzinfo=dt.timezone.utc)
        return parsed.astimezone(dt.timezone.utc)
    except ValueError:
        return None


def parse_size(value: str, unit: str) -> int:
    try:
        num = float(value)
    except ValueError:
        return 0
    mult = UNIT_MULTIPLIERS.get(unit.lower(), 1)
    return int(num * mult)


def strip_ansi(text: str) -> str:
    return ANSI_RE.sub("", text)


def parse_progress_line(line: str, blobs: dict[str, tuple[int, int]]) -> tuple[int, int, str | None]:
    """Update per-blob byte map from one PTY/text output line.

    Returns (downloaded_bytes, total_bytes, phase_hint).
    """
    clean = strip_ansi(line).strip()
    if not clean:
        return sum_blobs(blobs) + (None,)

    m = BLOB_PROGRESS_RE.search(clean)
    if m:
        blob_id = m.group(1)[:12]
        done = parse_size(m.group(2), m.group(3))
        total = parse_size(m.group(4), m.group(5))
        if total > 0 and done > total:
            done = total
        blobs[blob_id] = (done, total)
        return sum_blobs(blobs) + ("pulling",)

    m_done = BLOB_DONE_RE.search(clean)
    if m_done:
        blob_id = m_done.group(1)[:12]
        prev_done, prev_total = blobs.get(blob_id, (0, 0))
        if prev_total > 0:
            blobs[blob_id] = (prev_total, prev_total)
        elif prev_done > 0:
            blobs[blob_id] = (prev_done, prev_done)
        else:
            blobs[blob_id] = (1, 1)
        return sum_blobs(blobs) + ("pulling",)

    m_plain = BLOB_PLAIN_RE.search(clean)
    if m_plain:
        blob_id = m_plain.group(1)[:12]
        if blob_id not in blobs:
            blobs[blob_id] = (0, 0)
        return sum_blobs(blobs) + ("pulling",)

    lower = clean.lower()
    if "writing manifest" in lower or "copying config" in lower:
        return sum_blobs(blobs) + ("committing",)
    if "trying to pull" in lower or "getting image source signatures" in lower:
        return sum_blobs(blobs) + ("pulling",)
    return sum_blobs(blobs) + (None,)


def sum_blobs(blobs: dict[str, tuple[int, int]]) -> tuple[int, int]:
    done = sum(v[0] for v in blobs.values() if v[1] > 1)
    total = sum(v[1] for v in blobs.values() if v[1] > 1)
    return done, total


def resolve_data_dir() -> str:
    env_dir = os.environ.get("MOSHIRO_DATA_DIR", "").strip()
    if env_dir:
        return env_dir
    try:
        res = subprocess.run(
            ["podman", "volume", "inspect", "moshiro-data", "--format", "{{.Mountpoint}}"],
            capture_output=True,
            text=True,
            timeout=10,
            check=False,
        )
        mp = res.stdout.strip()
        if res.returncode == 0 and mp:
            return mp
    except OSError:
        pass
    return os.path.expanduser("~/.local/share/containers/storage/volumes/moshiro-data/_data")


class VolumeIO:
    """Permission-safe atomic reader/writer for Podman volume files."""

    def __init__(self, data_dir: str) -> None:
        self.data_dir = data_dir
        self.rootless = os.geteuid() != 0

    def path(self, name: str) -> str:
        return os.path.join(self.data_dir, name)

    def exists(self, name: str) -> bool:
        return os.path.exists(self.path(name))

    def read_bytes(self, name: str) -> bytes | None:
        p = self.path(name)
        try:
            with open(p, "rb") as f:
                return f.read()
        except OSError:
            if not self.rootless:
                return None
            res = subprocess.run(
                ["podman", "unshare", "/bin/sh", "-c", 'cat "$1" 2>/dev/null', "_", p],
                capture_output=True,
                timeout=15,
                check=False,
            )
            return res.stdout if res.returncode == 0 else None

    def read_json(self, name: str) -> dict[str, Any] | None:
        raw = self.read_bytes(name)
        if not raw:
            return None
        try:
            obj = json.loads(raw.decode("utf-8", errors="replace"))
            return obj if isinstance(obj, dict) else None
        except json.JSONDecodeError:
            return None

    def write_bytes(self, name: str, data: bytes) -> bool:
        if self.rootless:
            script = (
                'd="$1"; f="$2"; '
                'owner=$(stat -c "%u:%g" "$d"); '
                'tmp="$d/.tmp.$$"; '
                'cat > "$tmp" && chown "$owner" "$tmp" && chmod 0644 "$tmp" && mv -f "$tmp" "$d/$f"'
            )
            res = subprocess.run(
                ["podman", "unshare", "/bin/sh", "-c", script, "_", self.data_dir, name],
                input=data,
                capture_output=True,
                timeout=20,
                check=False,
            )
            return res.returncode == 0

        st = os.stat(self.data_dir)
        tmp = os.path.join(self.data_dir, f".tmp.{os.getpid()}.{time.time_ns()}")
        try:
            with open(tmp, "wb") as f:
                f.write(data)
            os.chown(tmp, st.st_uid, st.st_gid)
            os.chmod(tmp, 0o644)
            os.replace(tmp, self.path(name))
            return True
        except OSError:
            try:
                os.unlink(tmp)
            except OSError:
                pass
            return False

    def write_json(self, name: str, payload: dict[str, Any]) -> bool:
        raw = (json.dumps(payload, ensure_ascii=False) + "\n").encode("utf-8")
        return self.write_bytes(name, raw)

    def remove(self, name: str) -> None:
        p = self.path(name)
        if self.rootless:
            subprocess.run(
                ["podman", "unshare", "/bin/sh", "-c", 'rm -f "$1"', "_", p],
                capture_output=True,
                timeout=15,
                check=False,
            )
            return
        try:
            os.unlink(p)
        except OSError:
            pass


class UpdateLogger:
    def __init__(self, vol: VolumeIO) -> None:
        self.vol = vol
        self.lines: list[str] = []
        self._last_flush = 0.0
        existing = vol.read_bytes(LOG_FILE)
        if existing:
            text = existing.decode("utf-8", errors="replace")
            self.lines = [ln for ln in text.splitlines() if ln.strip()][-300:]

    def log(self, level: str, message: str) -> None:
        clean = strip_ansi(message).replace("\r", " ").replace("\n", " ").strip()
        if not clean:
            return
        lvl = level.upper()
        entry = f"[{iso_utc()}] [host] [{lvl}] {clean}"
        self.lines.append(entry)
        print(entry, flush=True)
        now = time.monotonic()
        if lvl in ("WARN", "ERROR") or (now - self._last_flush >= 2.0):
            try:
                self.flush()
            except Exception:
                pass

    def flush(self) -> None:
        payload = ("\n".join(self.lines[-400:]) + "\n").encode("utf-8")
        if len(payload) > MAX_LOG_BYTES:
            payload = payload[-MAX_LOG_BYTES:]
            nl = payload.find(b"\n")
            if nl >= 0:
                payload = payload[nl + 1 :]
        self.vol.write_bytes(LOG_FILE, payload)
        self._last_flush = time.monotonic()


class CancelledError(Exception):
    def __init__(self, reason: str = "user_cancelled") -> None:
        super().__init__(reason)
        self.reason = reason


class UpdateTimeoutError(Exception):
    pass


def discover_managed_units() -> list[dict[str, str]]:
    """Find running Moshiro Quadlet containers with AutoUpdate enabled."""
    res = subprocess.run(
        ["podman", "ps", "--all", "--format", "json"],
        capture_output=True,
        text=True,
        timeout=20,
        check=False,
    )
    if res.returncode != 0 or not res.stdout.strip():
        return []
    try:
        items = json.loads(res.stdout)
    except json.JSONDecodeError:
        return []

    units: list[dict[str, str]] = []
    for item in items:
        labels = item.get("Labels") or {}
        names = item.get("Names") or []
        name = names[0] if isinstance(names, list) and names else str(names or "")
        unit = labels.get("PODMAN_SYSTEMD_UNIT", "")
        policy = labels.get("io.containers.autoupdate", "")
        image = item.get("Image", "")
        image_id = item.get("ImageID", "")
        if not unit or not image:
            continue
        if policy not in ("registry", "local"):
            continue
        if not (name.startswith("moshiro") or unit.startswith("moshiro")):
            continue
        units.append(
            {
                "unit": unit,
                "container": name,
                "image": image,
                "image_id": image_id,
                "policy": policy,
                "rollback_tag": f"localhost/moshiro-rollback-{name}:prev",
            }
        )
    # Update backend first or agent first? Pull both first, then restart backend + agent.
    units.sort(key=lambda u: (0 if "backend" in u["container"] else 1, u["container"]))
    return units


def inspect_image_id(image_ref: str) -> str:
    res = subprocess.run(
        ["podman", "image", "inspect", image_ref, "--format", "{{.Id}}"],
        capture_output=True,
        text=True,
        timeout=15,
        check=False,
    )
    return res.stdout.strip() if res.returncode == 0 else ""


def check_cancel(vol: VolumeIO, triggered_at: dt.datetime | None) -> str | None:
    cancel = vol.read_json(CANCEL_FILE)
    if not cancel:
        return None
    cancelled_at = parse_iso(cancel.get("cancelled_at"))
    if triggered_at and cancelled_at and cancelled_at < triggered_at:
        return None
    return str(cancel.get("reason") or "user_cancelled")


def is_transient_registry_error(output: str) -> bool:
    low = output.lower()
    return any(
        token in low
        for token in (
            "eof",
            "timeout",
            "timed out",
            "connection reset",
            "temporary failure",
            "tls handshake",
            "502",
            "503",
            "504",
        )
    )


def normalize_mirror(raw: str | None) -> str:
    val = (raw or "").strip()
    if not val:
        return DEFAULT_IMAGE_MIRROR
    if val.lower() in ("off", "none", "disabled"):
        return ""
    for prefix in ("https://", "http://"):
        if val.startswith(prefix):
            val = val[len(prefix) :]
    return val.strip("/")


def normalize_policy(raw: str | None) -> str:
    val = (raw or "").strip().lower()
    if val in ("auto", "mirror", "direct"):
        return val
    return "mirror"


def build_pull_candidates(image: str, policy: str, mirror: str) -> list[tuple[str, str]]:
    """Return ordered list of (source_kind, image_ref) candidates for pulling."""
    mirror_host = normalize_mirror(mirror)
    mirror_ref = ""
    if mirror_host and not image.startswith(mirror_host + "/"):
        mirror_ref = f"{mirror_host}/{image}"
    if policy == "direct" or not mirror_ref:
        return [("direct", image)]
    if policy == "mirror":
        return [("mirror", mirror_ref), ("direct", image)]
    return [("direct", image), ("mirror", mirror_ref)]


def pull_image_with_fallback(
    image: str,
    policy: str,
    mirror: str,
    deadline_mono: float,
    vol: VolumeIO,
    triggered_at: dt.datetime | None,
    logger: UpdateLogger,
    on_progress: Any,
) -> tuple[bool, str]:
    candidates = build_pull_candidates(image, policy, mirror)
    last_err = ""
    for idx, (source_kind, pull_ref) in enumerate(candidates):
        if idx > 0:
            logger.log("WARN", f"主源拉取失败，自动切换{'加速镜像' if source_kind == 'mirror' else '官方直连'}兜底: {pull_ref}")
        ok, err = pull_image_with_pty(pull_ref, deadline_mono, vol, triggered_at, logger, on_progress)
        if ok:
            if source_kind == "mirror" and pull_ref != image:
                tag_res = subprocess.run(
                    ["podman", "tag", pull_ref, image],
                    capture_output=True,
                    text=True,
                    timeout=20,
                    check=False,
                )
                if tag_res.returncode != 0:
                    tag_err = (tag_res.stderr or tag_res.stdout).strip()
                    last_err = f"镜像打标失败 ({pull_ref} -> {image}): {tag_err}"
                    logger.log("ERROR", last_err)
                    continue
                logger.log("INFO", f"已通过镜像源拉取并映射 {pull_ref} -> {image}")
            return True, ""
        last_err = err
    return False, last_err


def pull_image_with_pty(
    image: str,
    deadline_mono: float,
    vol: VolumeIO,
    triggered_at: dt.datetime | None,
    logger: UpdateLogger,
    on_progress: Any,
) -> tuple[bool, str]:
    """Run `podman pull <image>` in a PTY and stream real-time byte progress."""
    last_err = ""
    for attempt in range(1, PULL_RETRIES + 1):
        if time.monotonic() >= deadline_mono:
            raise UpdateTimeoutError("拉取镜像超过 10 分钟超时")
        cancel_reason = check_cancel(vol, triggered_at)
        if cancel_reason:
            raise CancelledError(cancel_reason)

        logger.log("INFO", f"拉取镜像 {image}（第 {attempt}/{PULL_RETRIES} 次）")
        master_fd, slave_fd = pty.openpty()
        env = os.environ.copy()
        env.setdefault("TERM", "xterm-256color")
        env.setdefault("COLUMNS", "120")

        proc = subprocess.Popen(
            ["podman", "pull", image],
            stdin=slave_fd,
            stdout=slave_fd,
            stderr=slave_fd,
            env=env,
            close_fds=True,
            start_new_session=True,
        )
        os.close(slave_fd)

        blobs: dict[str, tuple[int, int]] = {}
        buf = ""
        output_lines: list[str] = []
        last_report = 0.0
        try:
            while True:
                if time.monotonic() >= deadline_mono:
                    terminate_process_group(proc)
                    raise UpdateTimeoutError(f"拉取镜像 {image} 超过 10 分钟超时")
                cancel_reason = check_cancel(vol, triggered_at)
                if cancel_reason:
                    terminate_process_group(proc)
                    raise CancelledError(cancel_reason)

                ready, _, _ = select.select([master_fd], [], [], 0.25)
                if ready:
                    try:
                        chunk = os.read(master_fd, 4096)
                    except OSError as exc:
                        if exc.errno == errno.EIO:
                            chunk = b""
                        else:
                            raise
                    if not chunk:
                        break
                    buf += chunk.decode("utf-8", errors="replace")
                    parts = re.split(r"[\r\n]+", buf)
                    buf = parts.pop()
                    for part in parts:
                        clean = strip_ansi(part).strip()
                        if not clean:
                            continue
                        done_b, total_b, phase = parse_progress_line(clean, blobs)
                        # Log meaningful lines (skip noisy repeated progress frames).
                        if not BLOB_PROGRESS_RE.search(clean):
                            output_lines.append(clean)
                            if len(output_lines) <= 40:
                                logger.log("INFO", clean)
                        now_m = time.monotonic()
                        if now_m - last_report >= 0.5 or phase == "committing":
                            on_progress(done_b, total_b, phase or "pulling")
                            last_report = now_m
                elif proc.poll() is not None:
                    break
        finally:
            try:
                os.close(master_fd)
            except OSError:
                pass
            if proc.poll() is None:
                terminate_process_group(proc)

        rc = proc.wait()
        if buf.strip():
            clean = strip_ansi(buf).strip()
            if clean and not BLOB_PROGRESS_RE.search(clean):
                output_lines.append(clean)
                logger.log("INFO", clean)

        if rc == 0:
            done_b, total_b = sum_blobs(blobs)
            on_progress(max(done_b, total_b), total_b, "committing")
            return True, ""

        last_err = "; ".join(output_lines[-4:]) or f"podman pull exit code {rc}"
        logger.log("WARN", f"拉取镜像 {image} 失败（退出码 {rc}）: {last_err}")
        if attempt < PULL_RETRIES and is_transient_registry_error(last_err):
            sleep_until = min(time.monotonic() + 3.0 * attempt, deadline_mono)
            while time.monotonic() < sleep_until:
                cancel_reason = check_cancel(vol, triggered_at)
                if cancel_reason:
                    raise CancelledError(cancel_reason)
                time.sleep(0.3)
            continue
        return False, last_err

    return False, last_err


def terminate_process_group(proc: subprocess.Popen[Any]) -> None:
    try:
        os.killpg(os.getpgid(proc.pid), signal.SIGTERM)
    except OSError:
        try:
            proc.terminate()
        except OSError:
            return
    deadline = time.monotonic() + 5.0
    while proc.poll() is None and time.monotonic() < deadline:
        time.sleep(0.1)
    if proc.poll() is None:
        try:
            os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
        except OSError:
            try:
                proc.kill()
            except OSError:
                pass


def verify_unit_healthy(
    unit_info: dict[str, str],
    deadline_mono: float,
    logger: UpdateLogger,
) -> tuple[bool, str]:
    unit = unit_info["unit"]
    container = unit_info["container"]
    verify_end = min(time.monotonic() + HEALTH_VERIFY_SEC, deadline_mono)
    while time.monotonic() < verify_end:
        active = subprocess.run(
            ["systemctl", "--user", "is-active", unit],
            capture_output=True,
            text=True,
            timeout=10,
            check=False,
        )
        if active.returncode != 0 or active.stdout.strip() != "active":
            return False, f"服务 {unit} 启动后异常退出（状态: {active.stdout.strip()}）"
        state = subprocess.run(
            ["podman", "inspect", container, "--format", "{{.State.Status}}"],
            capture_output=True,
            text=True,
            timeout=10,
            check=False,
        )
        if state.returncode != 0 or state.stdout.strip() != "running":
            return False, f"容器 {container} 未保持运行状态（状态: {state.stdout.strip()}）"
        time.sleep(1.5)

    logger.log("INFO", f"服务单元 {unit} 启动验证通过")
    return True, ""


def restart_and_verify_unit(
    unit_info: dict[str, str],
    deadline_mono: float,
    logger: UpdateLogger,
) -> tuple[bool, str]:
    unit = unit_info["unit"]
    remaining = max(10, int(deadline_mono - time.monotonic()))
    logger.log("INFO", f"重启服务单元 {unit}")
    try:
        res = subprocess.run(
            ["systemctl", "--user", "restart", unit],
            capture_output=True,
            text=True,
            timeout=min(remaining, 120),
            check=False,
        )
    except subprocess.TimeoutExpired:
        return False, f"重启 {unit} 超时"
    if res.returncode != 0:
        err = (res.stderr or res.stdout or f"exit {res.returncode}").strip()
        return False, f"重启 {unit} 失败: {err}"
    return verify_unit_healthy(unit_info, deadline_mono, logger)


def rollback_units(units: list[dict[str, str]], logger: UpdateLogger) -> tuple[bool, str]:
    """Force-restore tagged previous images and restart units."""
    errors: list[str] = []
    for u in units:
        tag = u.get("rollback_tag", "")
        image = u.get("image", "")
        unit = u.get("unit", "")
        if not tag or not image or not unit:
            continue
        logger.log("WARN", f"回退镜像 {image} <- {tag} 并重启 {unit}")
        tag_res = subprocess.run(
            ["podman", "tag", tag, image],
            capture_output=True,
            text=True,
            timeout=20,
            check=False,
        )
        if tag_res.returncode != 0:
            errors.append(f"tag {image}: {(tag_res.stderr or tag_res.stdout).strip()}")
            continue
        rst = subprocess.run(
            ["systemctl", "--user", "restart", unit],
            capture_output=True,
            text=True,
            timeout=90,
            check=False,
        )
        if rst.returncode != 0:
            errors.append(f"restart {unit}: {(rst.stderr or rst.stdout).strip()}")
    if errors:
        return False, "; ".join(errors)
    return True, ""


def acquire_lock() -> Any:
    runtime_dir = os.environ.get("XDG_RUNTIME_DIR") or "/tmp"
    lock_path = os.path.join(runtime_dir, f"moshiro-auto-update-{os.geteuid()}.lock")
    fh = open(lock_path, "w", encoding="utf-8")
    fcntl.flock(fh.fileno(), fcntl.LOCK_EX)
    return fh


def main() -> int:
    lock_fh = acquire_lock()
    try:
        return run()
    finally:
        try:
            fcntl.flock(lock_fh.fileno(), fcntl.LOCK_UN)
            lock_fh.close()
        except OSError:
            pass


def run() -> int:
    data_dir = resolve_data_dir()
    vol = VolumeIO(data_dir)
    logger = UpdateLogger(vol)

    start_utc = utc_now()
    trig = vol.read_json(TRIGGER_FILE) or {}
    pol_cfg = vol.read_json(POLICY_FILE) or {}
    action = str(trig.get("action") or "apply").strip().lower()
    from_version = str(trig.get("from_version") or "").strip()
    target_version = str(trig.get("target_version") or "").strip()
    pull_policy = normalize_policy(
        trig.get("pull_policy") or pol_cfg.get("policy") or os.environ.get("MOSHIRO_CONTAINER_PULL_POLICY")
    )
    image_mirror = normalize_mirror(
        trig.get("image_mirror") or pol_cfg.get("mirror") or os.environ.get("MOSHIRO_CONTAINER_MIRROR")
    )
    triggered_at = parse_iso(trig.get("triggered_at")) or start_utc
    deadline_utc = parse_iso(trig.get("deadline_at")) or (start_utc + dt.timedelta(seconds=DEFAULT_TIMEOUT_SEC))
    max_deadline = start_utc + dt.timedelta(seconds=DEFAULT_TIMEOUT_SEC)
    if deadline_utc > max_deadline:
        deadline_utc = max_deadline
    remaining_sec = max(5.0, (deadline_utc - utc_now()).total_seconds())
    deadline_mono = time.monotonic() + remaining_sec

    def write_status(
        state: str,
        phase: str,
        message: str,
        progress: int = 0,
        downloaded_bytes: int = 0,
        total_bytes: int = 0,
        has_backup: bool = False,
        rolled_back: bool = False,
    ) -> None:
        payload: dict[str, Any] = {
            "state": state,
            "phase": phase,
            "message": message,
            "progress": max(0, min(100, int(progress))),
            "downloaded_bytes": max(0, int(downloaded_bytes)),
            "total_bytes": max(0, int(total_bytes)),
            "from_version": from_version,
            "target_version": target_version,
            "triggered_at": iso_utc(triggered_at),
            "deadline_at": iso_utc(deadline_utc),
            "updated_at": iso_utc(),
            "has_backup": has_backup,
            "rolled_back": rolled_back,
        }
        if not vol.write_json(STATUS_FILE, payload):
            logger.log("ERROR", f"写入状态文件 {STATUS_FILE} 失败")

    cancel_reason = check_cancel(vol, triggered_at)
    if cancel_reason:
        logger.log("INFO", f"检测到取消标记（{cancel_reason}），跳过本次容器更新")
        vol.remove(TRIGGER_FILE)
        if cancel_reason != "timeout_10m":
            write_status("cancelled", "cancelled", "已取消容器更新", progress=0, has_backup=vol.exists(ROLLBACK_FILE))
        logger.flush()
        return 0

    if action == "rollback":
        return run_rollback(vol, logger, write_status, deadline_mono)

    logger.log("INFO", f"接管容器更新任务: {from_version or '?'} -> {target_version or 'latest'}（超时截止: {iso_utc(deadline_utc)}）")
    units = discover_managed_units()
    if not units:
        msg = "未发现启用 AutoUpdate 的 Moshiro 容器单元"
        logger.log("ERROR", msg)
        vol.remove(TRIGGER_FILE)
        write_status("failed", "failed", msg)
        logger.flush()
        return 1

    # Step 1: Tag current running images for 10-minute failure & manual rollback.
    for u in units:
        if u["image_id"]:
            subprocess.run(
                ["podman", "tag", u["image_id"], u["rollback_tag"]],
                capture_output=True,
                text=True,
                timeout=15,
                check=False,
            )
    rollback_manifest = {
        "has_backup": True,
        "previous_version": from_version,
        "updated_at": iso_utc(),
        "units": units,
    }
    vol.write_json(ROLLBACK_FILE, rollback_manifest)
    logger.log("INFO", "已备份当前镜像标签用于失败自动回退: " + ", ".join(u["container"] for u in units))
    write_status("applying", "pulling", "宿主机已接管，正在拉取最新镜像", progress=5, has_backup=True)
    logger.flush()

    pulled_units: list[dict[str, str]] = []
    restarted_units: list[dict[str, str]] = []
    try:
        total_units = len(units)
        for idx, u in enumerate(units):
            base_pct = 5 + int((idx / total_units) * 75)
            span_pct = max(1, int(75 / total_units))
            img_name = u["image"]

            def report_pull(done_b: int, total_b: int, phase: str) -> None:
                if total_b > 0:
                    ratio = min(1.0, done_b / total_b)
                    pct = base_pct + int(ratio * span_pct)
                elif phase == "committing":
                    pct = base_pct + span_pct
                else:
                    pct = min(base_pct + span_pct - 2, base_pct + 5)
                msg = f"正在拉取镜像 {img_name}"
                if phase == "committing":
                    msg = f"正在写入镜像层 {img_name}"
                write_status(
                    "applying",
                    phase,
                    msg,
                    progress=pct,
                    downloaded_bytes=done_b,
                    total_bytes=total_b,
                    has_backup=True,
                )

            ok, err = pull_image_with_fallback(
                img_name, pull_policy, image_mirror, deadline_mono, vol, triggered_at, logger, report_pull
            )
            if not ok:
                raise RuntimeError(f"拉取镜像 {img_name} 失败: {err}")

            new_id = inspect_image_id(img_name)
            u["new_image_id"] = new_id
            if new_id and new_id != u["image_id"]:
                pulled_units.append(u)
                logger.log("INFO", f"{u['container']} 发现新镜像 {new_id[:12]}（旧 {u['image_id'][:12]}）")
            else:
                logger.log("INFO", f"{u['container']} 镜像 digest 未变化（{new_id[:12]}）")
            logger.flush()

        if not pulled_units:
            msg = "镜像仓库尚未同步到新版本（当前镜像已是最新 digest），请稍后重试"
            logger.log("WARN", msg)
            vol.remove(TRIGGER_FILE)
            write_status("failed", "unchanged", msg, progress=0, has_backup=True)
            logger.flush()
            return 1

        # Step 2: Restart updated units and verify health.
        write_status("applying", "restarting", "镜像拉取完成，正在重启容器服务", progress=85, has_backup=True)
        logger.flush()
        for idx, u in enumerate(pulled_units):
            if time.monotonic() >= deadline_mono:
                raise UpdateTimeoutError("容器重启超过 10 分钟超时")
            cancel_reason = check_cancel(vol, triggered_at)
            if cancel_reason:
                raise CancelledError(cancel_reason)

            restarted_units.append(u)
            pct = 86 + int(((idx + 1) / len(pulled_units)) * 12)
            write_status("applying", "restarting", f"正在重启并验证 {u['container']}", progress=pct, has_backup=True)
            ok, err = restart_and_verify_unit(u, deadline_mono, logger)
            if not ok:
                raise RuntimeError(err)
            logger.flush()

        vol.remove(TRIGGER_FILE)
        vol.remove(CANCEL_FILE)
        done_msg = f"容器更新已完成（{target_version}）" if target_version else "容器更新已完成"
        logger.log("INFO", done_msg)
        write_status("succeeded", "completed", done_msg, progress=100, has_backup=True)
        logger.flush()
        return 0

    except CancelledError as exc:
        logger.log("WARN", f"容器更新已中止（{exc.reason}）")
        vol.remove(TRIGGER_FILE)
        rolled = False
        if restarted_units:
            rb_ok, rb_err = rollback_units(restarted_units, logger)
            rolled = rb_ok
            if not rb_ok:
                logger.log("ERROR", f"中止后回退失败: {rb_err}")
        if exc.reason == "timeout_10m":
            msg = "容器更新超过 10 分钟未完成，已自动取消并回退上一版本" if rolled else "容器更新超过 10 分钟未完成，已自动取消触发"
            write_status("failed", "timeout", msg, progress=0, has_backup=True, rolled_back=rolled)
        else:
            write_status("cancelled", "cancelled", "已取消容器更新", progress=0, has_backup=True, rolled_back=rolled)
        logger.flush()
        return 0

    except (UpdateTimeoutError, RuntimeError) as exc:
        err_text = str(exc)
        logger.log("ERROR", f"容器更新失败: {err_text}")
        vol.remove(TRIGGER_FILE)
        rolled = False
        targets = restarted_units if restarted_units else pulled_units
        if targets:
            write_status("rolling_back", "rollback", "更新异常，正在强制回退至上一版本镜像", progress=0, has_backup=True)
            rb_ok, rb_err = rollback_units(targets, logger)
            rolled = rb_ok
            if rb_ok:
                logger.log("WARN", "已强制回退至上一版本镜像并重启服务")
            else:
                logger.log("ERROR", f"自动回退失败: {rb_err}")
        if isinstance(exc, UpdateTimeoutError):
            msg = f"容器更新超过 10 分钟未完成，已取消触发{'并强制回退至上一版本' if rolled else ''}"
        else:
            msg = f"{err_text}{'（已强制回退至上一版本）' if rolled else ''}"
        write_status("failed", "failed", msg, progress=0, has_backup=True, rolled_back=rolled)
        logger.flush()
        return 1


def run_rollback(vol: VolumeIO, logger: UpdateLogger, write_status: Any, deadline_mono: float) -> int:
    manifest = vol.read_json(ROLLBACK_FILE)
    if not manifest or not manifest.get("units"):
        msg = "未找到可回滚的上一版本容器镜像记录"
        logger.log("ERROR", msg)
        vol.remove(TRIGGER_FILE)
        write_status("failed", "failed", msg, progress=0, has_backup=False)
        logger.flush()
        return 1

    units = manifest["units"]
    prev_ver = str(manifest.get("previous_version") or "")
    logger.log("WARN", f"开始执行容器回滚至上一版本 {prev_ver or '(previous)'}")
    write_status("rolling_back", "rollback", "宿主机正在恢复上一版本镜像并重启容器", progress=35, has_backup=True)
    logger.flush()

    rb_ok, rb_err = rollback_units(units, logger)
    if not rb_ok:
        msg = f"容器回滚失败: {rb_err}"
        logger.log("ERROR", msg)
        vol.remove(TRIGGER_FILE)
        write_status("failed", "failed", msg, progress=0, has_backup=True)
        logger.flush()
        return 1

    for u in units:
        ok, err = verify_unit_healthy(u, deadline_mono, logger)
        if not ok:
            msg = f"容器回滚后健康检查失败: {err}"
            logger.log("ERROR", msg)
            vol.remove(TRIGGER_FILE)
            write_status("failed", "failed", msg, progress=0, has_backup=True)
            logger.flush()
            return 1

    vol.remove(TRIGGER_FILE)
    vol.remove(CANCEL_FILE)
    done_msg = f"容器已回滚到 {prev_ver}" if prev_ver else "容器已回滚到上一版本"
    logger.log("INFO", done_msg)
    write_status("succeeded", "completed", done_msg, progress=100, has_backup=True, rolled_back=True)
    logger.flush()
    return 0


if __name__ == "__main__":
    sys.exit(main())
