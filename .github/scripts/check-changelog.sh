#!/usr/bin/env bash
set -euo pipefail

version=${1:-}

extract_section() {
  local file="$1"
  local ver="$2"
  [[ -f "$file" ]] || return 0
  awk -v ver="$ver" '
    $0 ~ "^## \\[" ver "\\]" { in_sec = 1; next }
    in_sec && /^## \[/ { exit }
    in_sec { print }
  ' "$file" | sed '/^[[:space:]]*$/d'
}

if [[ ! -f CHANGELOG.md ]]; then
  echo "error: CHANGELOG.md is missing" >&2
  exit 1
fi

if ! grep -q '^## \[Unreleased\]' CHANGELOG.md; then
  echo "error: CHANGELOG.md must contain a '## [Unreleased]' heading" >&2
  exit 1
fi

if [[ -f docs/release-notes.md ]]; then
  if grep -Eq '^(## 下载地址|## 前端热更新产物)' docs/release-notes.md; then
    echo "error: docs/release-notes.md must not include download boilerplate headings" >&2
    exit 1
  fi
  if grep -Eq 'PR[[:space:]]*#[0-9]+' docs/release-notes.md; then
    echo "error: docs/release-notes.md is user-facing and must not contain developer PR numbers" >&2
    exit 1
  fi
fi

if [[ -n "$version" ]]; then
  if [[ ! $version =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
    echo "error: invalid release tag version '$version'" >&2
    exit 1
  fi

  dev_notes=$(extract_section "CHANGELOG.md" "$version")
  if [[ -z "$dev_notes" && -d docs/changelog ]]; then
    minor="${version%.*}"
    dev_notes=$(extract_section "docs/changelog/${minor}.md" "$version")
    if [[ -z "$dev_notes" ]]; then
      for f in docs/changelog/*.md; do
        dev_notes=$(extract_section "$f" "$version")
        [[ -n "$dev_notes" ]] && break
      done
    fi
  fi
  if [[ -z "$dev_notes" ]]; then
    echo "error: missing developer changelog entry '## [$version]' in CHANGELOG.md or docs/changelog/" >&2
    exit 1
  fi

  if [[ ! -f docs/release-notes.md ]]; then
    echo "error: missing user-facing docs/release-notes.md for release $version" >&2
    exit 1
  fi
  user_notes=$(extract_section "docs/release-notes.md" "$version")
  if [[ -z "$user_notes" && -d docs/release-notes ]]; then
    for f in docs/release-notes/*.md; do
      user_notes=$(extract_section "$f" "$version")
      [[ -n "$user_notes" ]] && break
    done
  fi
  if [[ -z "$user_notes" ]]; then
    echo "error: missing user-facing release notes '## [$version]' in docs/release-notes.md" >&2
    exit 1
  fi
fi

echo "Changelog and release-notes checks passed${version:+ for $version}."
