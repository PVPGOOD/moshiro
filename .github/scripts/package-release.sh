#!/usr/bin/env bash
set -euo pipefail

version=${1:-}
mode=${2:-}
if [[ ! $version =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
  echo 'Expected a release version such as v0.1.0' >&2
  exit 1
fi
targets=(linux/amd64 linux/arm64 windows/amd64 windows/arm64 darwin/amd64 darwin/arm64)
case "$mode" in
  --target)
    [[ ${3:-} =~ ^(linux|windows|darwin)/(amd64|arm64)$ ]] || exit 1
    targets=("$3")
    ;;
  ""|--web-only|--assemble) ;;
  *) echo "Unknown package mode: $mode" >&2; exit 1 ;;
esac
if [[ $mode != --target ]] && [[ ! -f web/display/dist/index.html || ! -f web/admin/dist/index.html ]]; then
  echo 'Build both frontends before packaging' >&2
  exit 1
fi

mkdir -p dist
output_dir=$(cd dist && pwd)

staging=$(mktemp -d)
trap 'rm -rf -- "$staging"' EXIT
mkdir "$staging/assets"

if [[ -z $mode || $mode == --target ]]; then
  commit=$(git rev-parse --short=7 HEAD 2>/dev/null || echo "dev")
  build_time=$(date -u +"%Y-%m-%dT%H:%M:%SZ")
  backend_ldflags="-s -w -X moshiro/internal/buildinfo.Version=$version -X moshiro/internal/buildinfo.Commit=$commit -X moshiro/internal/buildinfo.BuildTime=$build_time"
  agent_ldflags="-s -w -X moshiro-agent/internal/buildinfo.Version=$version -X moshiro-agent/internal/buildinfo.Commit=$commit -X moshiro-agent/internal/buildinfo.BuildTime=$build_time"

  # 仅限制部分包的内联，保留运行时、密码运算和 QUIC 的默认优化。
  agent_flags=(
    -gcflags='moshiro-agent/...=-l'
    -gcflags='archive/...=-l'
    -gcflags='net/http/...=-l'
    -gcflags='crypto/x509/...=-l'
    -gcflags='crypto/tls=-l'
  )

  for target in "${targets[@]}"; do
    os=${target%/*}
    arch=${target#*/}
    extension=''
    if [[ $os == windows ]]; then
      extension='.exe'
    fi
    for component in agent backend; do
      if [[ $os == darwin && $component == backend ]]; then continue; fi
      name="moshiro-$component-$os-$arch"
      binary="moshiro-$component$extension"
      out="$staging/$binary"
      if [[ $component == agent ]]; then
        (cd agent && CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath "${agent_flags[@]}" -ldflags "$agent_ldflags" -o "$out" ./cmd/agent)
      else
        CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "$backend_ldflags" -o "$out" ./backend/cmd/backend
      fi
      if [[ $os == linux && $mode != --target ]]; then
        mkdir -p "$output_dir/bin/linux-$arch"
        cp "$out" "$output_dir/bin/linux-$arch/moshiro-$component"
      fi
      if [[ $os == windows ]]; then
        (cd "$staging" && zip -9q "assets/$name.zip" "$binary")
      else
        tar -cf - -C "$staging" "$binary" | gzip -9n > "$staging/assets/$name.tar.gz"
      fi
    done
  done
fi

if [[ $mode == --target ]]; then
  mv -f -- "$staging/assets/"* "$output_dir/"
  exit 0
fi

if [[ $mode == --assemble ]]; then
  for target in "${targets[@]}"; do
    platform="${target%/*}-${target#*/}"
    ext=tar.gz
    if [[ $target == windows/* ]]; then ext=zip; fi
    for component in agent backend; do
      if [[ $target == darwin/* && $component == backend ]]; then continue; fi
      archive="moshiro-$component-$platform.$ext"
      cp "$output_dir/$archive" "$staging/assets/"
      if [[ $target == linux/* ]]; then
        mkdir -p "$output_dir/bin/$platform"
        tar -xzf "$staging/assets/$archive" -C "$output_dir/bin/$platform" "moshiro-$component"
      fi
    done
  done
fi

tar -czf "$staging/assets/moshiro-web-display.tar.gz" -C web/display/dist .
tar -czf "$staging/assets/moshiro-web-admin.tar.gz" -C web/admin/dist .

(
  cd "$staging/assets"
  shopt -s nullglob
  files=(*.tar.gz *.zip)
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "${files[@]}" > SHA256SUMS
  else
    shasum -a 256 "${files[@]}" > SHA256SUMS
  fi
)
mv -f -- "$staging/assets/"* "$output_dir/"
