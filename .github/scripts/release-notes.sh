#!/usr/bin/env bash
set -euo pipefail

version=${1:-}
repo=${2:-${GH_REPO:-PVPGOOD/moshiro}}

if [[ -z "$version" ]]; then
  echo "usage: $0 <version> [owner/repo]" >&2
  exit 1
fi

base="https://github.com/${repo}/releases/download/${version}"

cat <<EOF
## 下载地址

> 下载对应平台发行包及 \`SHA256SUMS\`，校验后解压运行。容器部署见 [容器与部署说明](https://github.com/${repo}/blob/${version}/docs/deploy.md)。

### Linux
- [amd64](${base}/moshiro-linux-amd64.tar.gz) | [arm64](${base}/moshiro-linux-arm64.tar.gz)

### Windows
- [amd64](${base}/moshiro-windows-amd64.zip) | [arm64](${base}/moshiro-windows-arm64.zip)

### macOS
- 暂未提供预构建发行包，可使用 Go 从源码运行

### 前端与校验文件
- [\`moshiro-web-display.tar.gz\`](${base}/moshiro-web-display.tar.gz) | [\`moshiro-web-admin.tar.gz\`](${base}/moshiro-web-admin.tar.gz) | [\`SHA256SUMS\`](${base}/SHA256SUMS)

## 更新日志

EOF

section=""
if [[ -f CHANGELOG.md ]]; then
  section=$(awk -v ver="$version" '
    $0 ~ "^## \\[" ver "\\]" { in_sec = 1; next }
    in_sec && /^## \[/ { exit }
    in_sec { print }
  ' CHANGELOG.md | sed '/./,$!d')
fi

if [[ -n "$section" ]]; then
  printf '%s\n' "$section"
else
  printf '详见版本提交记录。\n'
fi

cat <<EOF

> 完整变更记录见 [\`CHANGELOG.md\`](https://github.com/${repo}/blob/${version}/CHANGELOG.md)
EOF
