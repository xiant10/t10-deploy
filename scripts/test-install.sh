#!/bin/sh
# install.sh against a release built here and served from a folder: it installs
# the binary for this machine, and a corrupted archive installs nothing.
set -eu
cd "$(dirname "$0")/.."
rel=$(scripts/build-release.sh v9.9.9)
trap 'rm -rf "$rel" "$dest"' EXIT
dest=$(mktemp -d)

T10_DEPLOY_BASE_URL="file://$rel" sh install.sh --version v9.9.9 --dir "$dest/bin" >/dev/null
[ "$("$dest/bin/t10-deploy" version)" = v9.9.9 ] || { echo "FAIL: installed binary doesn't print v9.9.9" >&2; exit 1; }

for f in "$rel"/t10-deploy_v9.9.9_*_*.tar.gz; do printf x >> "$f"; done
if T10_DEPLOY_BASE_URL="file://$rel" sh install.sh --version v9.9.9 --dir "$dest/bad" >/dev/null 2>&1; then
	echo "FAIL: a corrupted archive was installed" >&2; exit 1
fi
[ ! -e "$dest/bad/t10-deploy" ] || { echo "FAIL: a binary was left behind" >&2; exit 1; }
echo "install.sh: ok"
