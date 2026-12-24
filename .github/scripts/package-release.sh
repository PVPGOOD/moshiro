#!/usr/bin/env bash
set -euo pipefail

version=${1:-}
if [[ ! $version =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
  echo 'Expected a release version such as v0.1.0' >&2
  exit 1
fi
if [[ ! -f web/display/dist/index.html || ! -f web/admin/dist/index.html ]]; then
  echo 'Build both frontends before packaging' >&2
  exit 1
fi

mkdir -p dist
output_dir=$(cd dist && pwd)
staging=$(mktemp -d)
trap 'rm -rf -- "$staging"' EXIT

for target in linux/amd64 linux/arm64 windows/amd64 windows/arm64; do
  os=${target%/*}
  arch=${target#*/}
  name="moshiro-$version-$os-$arch"
  package="$staging/$name"
  mkdir -p "$package/web"
  cp -R web/display/dist "$package/web/display"
  cp -R web/admin/dist "$package/web/admin"

  extension=''
  if [[ $os == windows ]]; then
    extension='.exe'
  fi
  for component in agent backend; do
    CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath \
      -o "$package/moshiro-$component$extension" "./$component/cmd/$component"
  done

  if [[ $os == windows ]]; then
    archive="$name.zip"
    (cd "$package" && zip -qr "$staging/$archive" .)
  else
    archive="$name.tar.gz"
    tar -czf "$staging/$archive" -C "$package" .
  fi
  mv -f -- "$staging/$archive" "$output_dir/"
done
