#!/usr/bin/env bash
set -euo pipefail

version=${1:-}
repo=${2:-${GH_REPO:-PVPGOOD/moshiro}}
scope=${3:-full}

if [[ -z "$version" ]]; then
  echo "usage: $0 <version> [owner/repo] [full|web]" >&2
  exit 1
fi

base="https://github.com/${repo}/releases/download/${version}"

extract_section() {
  local file="$1"
  [[ -f "$file" ]] || return 0
  awk -v ver="$version" '
    $0 ~ "^## \\[" ver "\\]" { in_sec = 1; next }
    in_sec && /^## \[/ { exit }
    in_sec { print }
  ' "$file" | sed '/./,$!d'
}

# Prefer user-facing docs/release-notes.md, falling back to CHANGELOG.md / archives.
section=$(extract_section "docs/release-notes.md")
if [[ -z "$section" && -d docs/release-notes ]]; then
  for f in docs/release-notes/*.md; do
    section=$(extract_section "$f")
    [[ -n "$section" ]] && break
  done
fi
if [[ -z "$section" ]]; then
  section=$(extract_section "CHANGELOG.md")
fi
if [[ -z "$section" && -d docs/changelog ]]; then
  minor="${version%.*}"
  section=$(extract_section "docs/changelog/${minor}.md")
  if [[ -z "$section" ]]; then
    for f in docs/changelog/*.md; do
      section=$(extract_section "$f")
      [[ -n "$section" ]] && break
    done
  fi
fi

cat <<EOF
## 更新说明

EOF

if [[ -n "$section" ]]; then
  printf '%s\n' "$section"
else
  printf '详见版本提交记录。\n'
fi

if [[ "$scope" == "web" ]]; then
  cat <<EOF

## 前端热更新产物

> 本版本仅包含前端静态资源变更，可在管理后台点击「立即更新前端」自动校验并原子替换（免重启进程或容器），无需重新拉取后端镜像。

- [\`moshiro-web-display.tar.gz\`](${base}/moshiro-web-display.tar.gz) | [\`moshiro-web-admin.tar.gz\`](${base}/moshiro-web-admin.tar.gz) | [\`SHA256SUMS\`](${base}/SHA256SUMS)

> 开发者详细变更见 [\`CHANGELOG.md\`](https://github.com/${repo}/blob/${version}/CHANGELOG.md)
EOF
else
  cat <<EOF

## 下载地址

> 下载对应平台发行包及 \`SHA256SUMS\`，校验后解压运行。容器部署见 [容器与部署说明](https://github.com/${repo}/blob/${version}/docs/deploy.md)。

每个压缩包只含一个可执行文件。部署节点只需 Agent，首次部署 Backend 请另下载下方两份通用前端资源。

| 系统 | Backend | Agent |
| --- | --- | --- |
| Linux | [amd64](${base}/moshiro-backend-linux-amd64.tar.gz) / [arm64](${base}/moshiro-backend-linux-arm64.tar.gz) | [amd64](${base}/moshiro-agent-linux-amd64.tar.gz) / [arm64](${base}/moshiro-agent-linux-arm64.tar.gz) |
| Windows | [amd64](${base}/moshiro-backend-windows-amd64.zip) / [arm64](${base}/moshiro-backend-windows-arm64.zip) | [amd64](${base}/moshiro-agent-windows-amd64.zip) / [arm64](${base}/moshiro-agent-windows-arm64.zip) |
| macOS | — | [amd64](${base}/moshiro-agent-darwin-amd64.tar.gz) / [arm64](${base}/moshiro-agent-darwin-arm64.tar.gz) |

### 前端与校验文件
- [\`moshiro-web-display.tar.gz\`](${base}/moshiro-web-display.tar.gz) | [\`moshiro-web-admin.tar.gz\`](${base}/moshiro-web-admin.tar.gz) | [\`SHA256SUMS\`](${base}/SHA256SUMS)

> 开发者详细变更见 [\`CHANGELOG.md\`](https://github.com/${repo}/blob/${version}/CHANGELOG.md)
EOF
fi
