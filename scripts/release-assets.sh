#!/bin/sh
# Writes a data release's assets into a directory: <tag>.yaml and
# <tag>.yaml.sha256 (the digest, then the file's name), from releases/<tag>.yaml.
# The tool fetches them as <base>/<tag>/<tag>.yaml; see docs/releases.md.
#
#   scripts/release-assets.sh v2026.12.11 [outdir]
set -eu
tag=${1:?usage: release-assets.sh <release tag> [outdir]}
cd "$(dirname "$0")/.."
src=releases/$tag.yaml
[ -f "$src" ] || { echo "release-assets: no $src" >&2; exit 1; }
[ "$(sed -n 's/^release: *//p' "$src")" = "$tag" ] || { echo "release-assets: $src doesn't say release: $tag" >&2; exit 1; }
out=${2:-$(mktemp -d)}
mkdir -p "$out"
cp "$src" "$out/$tag.yaml"
if command -v sha256sum >/dev/null 2>&1; then sum=$(sha256sum "$src" | awk '{print $1}'); else sum=$(shasum -a 256 "$src" | awk '{print $1}'); fi
printf '%s  %s.yaml\n' "$sum" "$tag" > "$out/$tag.yaml.sha256"
echo "$out"
