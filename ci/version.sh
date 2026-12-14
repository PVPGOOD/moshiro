#!/usr/bin/env bash
# 从 GitHub tag 读取发布版本。apply 为前端构建写入版本。
MOSHIRO_TAG="${GITHUB_REF_NAME:-}"
if [[ ! "$MOSHIRO_TAG" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
  echo 'Release tags must be vMAJOR.MINOR.PATCH' >&2
  return 2 2>/dev/null || exit 2
fi
export MOSHIRO_TAG MOSHIRO_VERSION="${MOSHIRO_TAG#v}"

if [[ "${BASH_SOURCE[0]}" == "$0" && "${1:-}" == apply ]]; then
  set -euo pipefail
  cd "$(dirname "$0")/.."
  for manifest in web/package.json web/display/package.json web/admin/package.json; do
    sed -i -E "0,/\"version\": \"[^\"]*\"/s//\"version\": \"$MOSHIRO_VERSION\"/" "$manifest"
  done
fi
