#!/usr/bin/env python3
"""Minimal Unix socket bridge forwarding structured JSON requests to /usr/local/sbin/moshiro-ops-helper."""
import json
import os
import socket
import subprocess

SOCKET_PATH = os.environ.get("MOSHIRO_OPS_SOCKET", "/run/moshiro-ops/ops.sock")
HELPER_PATH = os.environ.get("MOSHIRO_OPS_HELPER", "/usr/local/sbin/moshiro-ops-helper")
ALLOWED_ACTIONS = {"pkg_check", "pkg_upgrade", "reboot"}


def handle_conn(conn: socket.socket) -> None:
    try:
        data = b""
        while b"\n" not in data and len(data) < 65536:
            chunk = conn.recv(4096)
            if not chunk:
                break
            data += chunk
        req = json.loads(data.decode("utf-8").strip() or "{}")
        action = str(req.get("action", "")).strip()
        if action not in ALLOWED_ACTIONS:
            conn.sendall(b'{"ok":false,"exit_code":-1,"error":"action not allowed"}\n')
            return
        cmd = [HELPER_PATH, action]
        if req.get("security_only"):
            cmd.append("--security-only")
        if req.get("dry_run"):
            cmd.append("--dry-run")
        delay = int(req.get("delay_sec") or 0)
        if delay > 0:
            cmd.append(f"--delay={min(delay, 600)}")
        pkgs = req.get("packages") or []
        if isinstance(pkgs, list) and pkgs:
            cmd.append("--")
            cmd.extend(str(p) for p in pkgs[:32])
        timeout = min(max(int(req.get("timeout_sec") or 180), 10), 600)
        proc = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout)
        out = (proc.stdout or "").strip() or json.dumps({
            "ok": proc.returncode == 0,
            "exit_code": proc.returncode,
            "stderr_tail": (proc.stderr or "")[-4096:],
        })
        conn.sendall((out + "\n").encode("utf-8"))
    except Exception as exc:
        conn.sendall((json.dumps({"ok": False, "exit_code": -1, "error": str(exc)}) + "\n").encode("utf-8"))
    finally:
        conn.close()


def main() -> None:
    os.makedirs(os.path.dirname(SOCKET_PATH), exist_ok=True)
    if os.path.exists(SOCKET_PATH):
        os.unlink(SOCKET_PATH)
    srv = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    srv.bind(SOCKET_PATH)
    os.chmod(SOCKET_PATH, 0o660)
    srv.listen(8)
    while True:
        conn, _ = srv.accept()
        handle_conn(conn)


if __name__ == "__main__":
    main()
