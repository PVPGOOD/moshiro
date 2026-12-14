#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

source ci/version.sh
tag="$MOSHIRO_TAG"
version="$MOSHIRO_VERSION"
export RELEASE_SEQUENCE="$(date +%s)"
repo="${GITHUB_REPOSITORY:?}"
image_root="ghcr.io/${repo,,}"
source_label="org.opencontainers.image.source=https://github.com/$repo"
incoming=".release/incoming"
assets=".release/assets"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir -p "$assets"

# Re-running a published tag leaves its assets and image tags untouched.
release="$(gh release list --repo "$repo" --limit 100 --json tagName,isDraft,isPrerelease)"
if jq -e --arg tag "$tag" 'any(.[]; .tagName == $tag and (.isDraft | not))' <<< "$release" >/dev/null; then
  echo "$tag is already published"
  exit 0
fi
latest="$(jq -r '.[] | select((.isDraft or .isPrerelease) | not) | .tagName' <<< "$release" \
  | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | sort -V | tail -n 1 || true)"
if [[ -n "$latest" && "$(printf '%s\n' "$latest" "$tag" | sort -V | tail -n 1)" != "$tag" ]]; then
  echo "$tag is older than published release $latest" >&2
  exit 1
fi
bash ci/release-notes.sh > "$work/notes.md"

[[ -n "${RELEASE_SIGNING_KEY:-}" ]] || { echo 'RELEASE_SIGNING_KEY is required' >&2; exit 2; }
umask 077
printf '%s\n' "$RELEASE_SIGNING_KEY" > "$work/key.pem"
openssl pkey -in "$work/key.pem" -pubout -outform DER -out "$work/signing-public.der"
openssl pkey -pubin -in packaging/update/release-key.pub.pem -outform DER -out "$work/release-public.der"
cmp "$work/signing-public.der" "$work/release-public.der" || { echo 'Signing key does not match the bundled public key' >&2; exit 1; }

for target in linux-x64 linux-arm64 windows-amd64 windows-arm64 macos-x64 macos-arm64; do
  extension=tar.gz
  case "$target" in windows-*) extension=zip ;; esac
  name="$target"
  [[ "$target" != linux-x64 ]] || name=linux-amd64
  install -m 0644 "$incoming/moshiro-agent-$tag-$name.$extension" "$assets/"
done
for rid in linux-x64 linux-arm64 linux-musl-arm64; do
  mkdir "$work/$rid"
  tar -xf "$incoming/binaries-$rid.tar" -C "$work/$rid"
done
bash ci/package-openwrt.sh "$work/linux-musl-arm64/agent" "$assets"
install -m 0644 packaging/compose/backend/compose.yaml "$assets/moshiro-compose-backend.yaml"
install -m 0644 packaging/compose/agent/compose.yaml "$assets/moshiro-compose-agent.yaml"
install -m 0644 packaging/openwrt/install.sh "$assets/moshiro-openwrt.sh"
publish_images() {
  local component="$1" image="$image_root/moshiro-$1"
  local arch rid context file base digest
  local -a digests=()
  for arch in amd64 arm64; do
    rid=linux-x64
    [[ "$arch" != arm64 ]] || rid=linux-arm64
    context="$work/context-$component-$arch"
    mkdir -p "$context/app"
    base=mcr.microsoft.com/dotnet/runtime-deps:10.0
    if [[ "$component" == agent ]]; then
      file=Agent.Containerfile
      if [[ "$arch" == arm64 ]]; then
        rid=linux-musl-arm64
        base=mcr.microsoft.com/dotnet/runtime-deps:10.0-alpine
      fi
      install -m 0755 "$work/$rid/agent/moshiro-agent" "$work/$rid/agent/fleet-enroll" "$context/app/"
      for library in "$work/$rid/agent/"*.so.*; do
        [[ ! -f "$library" ]] || install -m 0644 "$library" "$context/app/"
      done
      mkdir "$context/config"
      : > "$context/config/.keep"
      install -m 0755 packaging/container/entrypoint.sh "$context/entrypoint.sh"
    else
      file=Backend.Containerfile
      install -m 0755 "$work/$rid/backend/moshiro-backend" "$context/app/"
      mkdir "$context/data"
      : > "$context/data/.keep"
    fi
    docker buildx build --platform "linux/$arch" --provenance=false --sbom=false --push \
      --build-arg "APP_VERSION=$version" --build-arg "RUNTIME_BASE=$base" --label "$source_label" \
      --metadata-file "$context/digest.json" -f "packaging/container/$file" -t "$image:$version-$arch" "$context"
    digest="$(jq -er '."containerimage.digest"' "$context/digest.json")"
    digests+=("$image@$digest")
  done
  docker buildx imagetools create -t "$image:$version" --metadata-file "$work/$component.index.json" "${digests[@]}"
  digest="$(jq -er '."containerimage.descriptor".digest' "$work/$component.index.json")"
  bash ci/release-manifest.sh "$component" "$image" "$digest" "$work/$component"
  cp "$work/$component/manifest.json" "$assets/moshiro-$component-manifest.json"
  cp "$work/$component/manifest.sig" "$assets/moshiro-$component-manifest.sig"
}

publish_images agent
publish_images backend
(
  cd "$assets"
  sha256sum *.tar.gz *.zip *.yaml *.sh *.json *manifest*.sig > SHA256SUMS
  openssl dgst -sha256 -sign "$work/key.pem" -out "$work/checksums.sig" SHA256SUMS
  base64 -w0 "$work/checksums.sig" > SHA256SUMS.sig
)
if ! jq -e --arg tag "$tag" 'any(.[]; .tagName == $tag)' <<< "$release" >/dev/null; then
  gh release create "$tag" --repo "$repo" --verify-tag --title "$tag" --notes-file "$work/notes.md" --draft
fi
uploads=()
for asset in "$assets"/*; do
  case "${asset##*/}" in
    agent-linux-musl-arm64-*.tar.gz) uploads+=("$asset#OpenWrt ARM64 update package") ;;
    *) uploads+=("$asset") ;;
  esac
done
gh release upload "$tag" "${uploads[@]}" --repo "$repo" --clobber

for component in agent backend; do
  image="$image_root/moshiro-$component"
  docker buildx imagetools create -t "$image:latest" "$image:$version"
  docker buildx build --platform linux/amd64,linux/arm64 --provenance=false --sbom=false --push \
    --label "$source_label" \
    --label "org.moshiro.manifest=$(base64 -w0 "$work/$component/manifest.json")" \
    --label "org.moshiro.signature=$(cat "$work/$component/manifest.sig")" \
    -t "$image-manifest:release" -f - "$work/$component" <<'EOF'
FROM scratch
EOF
done
gh release edit "$tag" --repo "$repo" --notes-file "$work/notes.md" --draft=false --latest
