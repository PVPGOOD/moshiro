#!/usr/bin/env bash
set -euo pipefail

binaries="${1:?usage: package-openwrt.sh <binaries> <output-directory>}"
destination="${2:?}"
rid=linux-musl-arm64
[[ -n "${RELEASE_SIGNING_KEY:-}" ]] || { echo 'RELEASE_SIGNING_KEY is required' >&2; exit 2; }
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
source "$root/ci/version.sh"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
umask 077
mkdir -p "$work/stage" "$destination"
install -m 755 "$binaries/moshiro-agent" "$binaries/fleet-enroll" "$work/stage/"
install -m 755 "$root/packaging/openwrt/install.sh" "$work/stage/openwrt.sh"
install -m 755 "$root/packaging/openwrt/native-agent.init" "$work/stage/agent.init"
install -m 755 "$root/packaging/openwrt/updater.init" "$work/stage/updater.init"
tar --sort=name --mtime='UTC 2000-01-01' --owner=0 --group=0 --numeric-owner \
  -czf "$work/package.tar.gz" -C "$work/stage" agent.init fleet-enroll moshiro-agent openwrt.sh updater.init
hash="$(sha256sum "$work/package.tar.gz" | cut -d' ' -f1)"
size="$(stat -c%s "$work/package.tar.gz")"
package="agent-$rid-$hash.tar.gz"
seq="${RELEASE_SEQUENCE:-$(git -C "$root" show -s --format=%ct HEAD)}"
[[ "$seq" =~ ^[1-9][0-9]*$ ]] || { echo 'invalid release sequence' >&2; exit 2; }
manifest="$destination/manifest-$rid.json"
jq -cn --arg rid "$rid" --arg version "$MOSHIRO_VERSION" --arg package "$package" --arg sha256 "$hash" \
  --argjson size "$size" --argjson seq "$seq" \
  '{schema:1,component:"agent",channel:"release",rid:$rid,version:$version,package:$package,sha256:$sha256,size:$size,seq:$seq}' > "$manifest"
printf '%s\n' "$RELEASE_SIGNING_KEY" > "$work/key.pem"
openssl dgst -sha256 -sign "$work/key.pem" -out "$work/signature" "$manifest"
base64 -w0 "$work/signature" > "$destination/manifest-$rid.sig"
mv "$work/package.tar.gz" "$destination/$package"
echo "packaged signed OpenWrt Agent $MOSHIRO_VERSION ($rid)"
