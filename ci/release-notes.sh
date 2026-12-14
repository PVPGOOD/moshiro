#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
source ci/version.sh

tag_ref="refs/tags/$MOSHIRO_TAG"
if [[ "$(git cat-file -t "$tag_ref" 2>/dev/null)" != tag ]]; then
  echo 'Use an annotated release tag: git tag -a vMAJOR.MINOR.PATCH -F RELEASE_NOTES.md' >&2
  exit 2
fi
if [[ "$(git rev-parse "$tag_ref^{commit}")" != "$(git rev-parse HEAD)" ]]; then
  echo 'The release tag does not point to the checked-out commit' >&2
  exit 2
fi

notes="$(git for-each-ref --format='%(contents)' "$tag_ref")"
signature="$(git for-each-ref --format='%(contents:signature)' "$tag_ref")"
notes="${notes%"$signature"}"
if ! grep -Eq '^- [[:space:]]*[^[:space:]]' <<< "$notes"; then
  echo 'The release tag message must contain at least one change as a Markdown bullet (- ...)' >&2
  exit 2
fi

repo="${GITHUB_REPOSITORY:?}"
download="https://github.com/$repo/releases/download/$MOSHIRO_TAG"
image="ghcr.io/${repo,,}/moshiro"
agent="$download/moshiro-agent-$MOSHIRO_TAG"

cat <<EOF
## 下载地址

| 平台 | 原生 Agent |
| --- | --- |
| Linux | [x64](${agent}-linux-amd64.tar.gz) · [ARM64](${agent}-linux-arm64.tar.gz) |
| Windows | [x64](${agent}-windows-amd64.zip) · [ARM64](${agent}-windows-arm64.zip) |
| macOS | [Intel](${agent}-macos-x64.tar.gz) · [Apple Silicon](${agent}-macos-arm64.tar.gz) |
| OpenWrt | [ARM64 安装脚本]($download/moshiro-openwrt.sh) |

容器部署（Linux x64 / ARM64）：[Backend Compose]($download/moshiro-compose-backend.yaml)（推荐） · [Agent Compose]($download/moshiro-compose-agent.yaml) · [部署文档](https://github.com/$repo/blob/$MOSHIRO_TAG/docs/ops/deployment.md)

镜像：\`${image}-backend:$MOSHIRO_VERSION\` · \`${image}-agent:$MOSHIRO_VERSION\`

[SHA256SUMS]($download/SHA256SUMS) · [签名]($download/SHA256SUMS.sig)

## 本次更新

$notes
EOF
