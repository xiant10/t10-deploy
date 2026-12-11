#!/bin/sh
# Builds the release archives for a tag into a directory: one per platform,
# and checksums.txt. Nothing is compiled under emulation: Go cross-compiles.
#
#   scripts/build-release.sh v0.1.0 [outdir]     (outdir defaults to a new temp directory)
#
# Names: t10-deploy_<version>_<os>_<arch>.tar.gz, or .zip for windows. install.sh
# and the release workflow rely on them.
set -eu
version=${1:?usage: build-release.sh vX.Y.Z [outdir]}
cd "$(dirname "$0")/.."
out=${2:-$(mktemp -d)}
mkdir -p "$out"
out=$(cd "$out" && pwd) # absolute: the archives are written from inside other folders
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
for target in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64 windows/arm64; do
	os=${target%/*}
	arch=${target#*/}
	bin=t10-deploy
	[ "$os" != windows ] || bin=t10-deploy.exe
	dir="$work/$os-$arch"
	mkdir -p "$dir"
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags="-s -X main.version=$version" -o "$dir/$bin" ./cmd/t10-deploy
	name=t10-deploy_${version}_${os}_${arch}
	if [ "$os" = windows ]; then
		(cd "$dir" && zip -q "$out/$name.zip" "$bin")
	else
		tar -C "$dir" -czf "$out/$name.tar.gz" "$bin"
	fi
done
cp install.sh "$out/install.sh"
(cd "$out" && { command -v sha256sum >/dev/null && sha256sum t10-deploy_* || shasum -a 256 t10-deploy_*; } > checksums.txt)
echo "$out"
