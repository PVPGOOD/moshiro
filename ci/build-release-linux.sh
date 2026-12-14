#!/usr/bin/env bash
set -euo pipefail

rid="${1:?usage: build-release-linux.sh <rid>}"
case "$rid" in
  linux-x64|linux-arm64) static=false ;;
  linux-musl-arm64) static=true ;;
  *) echo "unsupported Linux RID: $rid" >&2; exit 2 ;;
esac
cd "$(dirname "${BASH_SOURCE[0]}")/.."
source ci/version.sh
export MOSHIRO_COMMIT="$(git rev-parse --short=10 HEAD)"
export MOSHIRO_BUILT_AT="$(git show -s --format=%cI HEAD)"

bundle=".release/bundle/$rid"
destination=".release/packages"
mkdir -p "$bundle/agent" "$destination"
options=(-c Release -r "$rid" -p:PublishAot=true -p:UseAotAnywhere=true
  --self-contained true -p:RuntimeFrameworkVersion=10.0.12 -p:Version="$MOSHIRO_VERSION")
dotnet publish backend/agent/src/MoShiro.Agent "${options[@]}" \
  -p:StaticMsQuic="$static" -p:StaticExecutable="$static" -o "$bundle/agent"
dotnet publish backend/fleet/tools/fleet-enroll "${options[@]}" \
  -p:StaticMsQuic="$static" -p:StaticExecutable="$static" -o "$bundle/agent"

members=(agent)
if [[ "$static" == true ]]; then
  for binary in moshiro-agent fleet-enroll; do
    if readelf -l "$bundle/agent/$binary" | grep INTERP; then
      echo "$binary requires a runtime loader" >&2
      exit 1
    fi
  done
else
  for app in display admin; do
    [[ -f "web/$app/dist/index.html" ]] || { echo "web/$app/dist is missing the built app" >&2; exit 1; }
  done
  arch=amd64
  [[ "$rid" != linux-arm64 ]] || arch=arm64
  quic=".release/quic/$arch"
  bash ci/fetch-quic-test-runtime.sh "$quic" "$arch"
  install -m 0644 "$quic"/runtime/*.so.* "$bundle/agent/"
  dotnet publish backend/src/MoShiro.Backend "${options[@]}" \
    -p:SqliteStaticLink=true -p:OpenApiGenerateDocuments=false -o "$bundle/backend"
  members+=(backend)
fi
bash ci/package-linux-agent.sh "$rid" "$bundle/agent" "$destination"
tar -cf "$destination/binaries-$rid.tar" -C "$bundle" "${members[@]}"
