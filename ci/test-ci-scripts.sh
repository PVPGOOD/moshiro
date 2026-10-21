#!/usr/bin/env bash
# CI 脚本和安装器的静态检查与单元测试（verify 的第一步）。
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
sh -n packaging/openwrt/install.sh
bash -n ci/publish-openwrt.sh
python3 scripts/test-linux-agent-build.py
python3 scripts/test-openwrt-updater.py
python3 scripts/test-guard-step.py
