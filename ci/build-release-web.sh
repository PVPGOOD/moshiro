#!/usr/bin/env bash
# 发布构建的前端：版本取自 tag，先写进工作区，前端才会带上对的版本。
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
bash ci/version.sh apply
npm ci --prefix web --prefer-offline
timeout 600 npm run build --prefix web
