#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
sh -n packaging/openwrt/install.sh
for script in version build-release-linux package-linux-agent package-openwrt publish-github-release release-manifest; do
  bash -n "ci/$script.sh"
done
python3 scripts/test-openwrt-updater.py
python3 scripts/test-container-updater.py
bash packaging/update/tests/feed-test.sh
