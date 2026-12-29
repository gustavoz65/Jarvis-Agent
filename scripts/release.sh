#!/bin/sh
# Builds the files of a release: scripts/release.sh VERSION [DIRECTORY]
set -eu
cd "$(dirname "$0")/.."
version=${1:?usage: scripts/release.sh VERSION [DIRECTORY]}
out=${2:-dist}
mkdir -p "$out"
out=$(cd "$out" && pwd)
work=$(mktemp -d)
trap 'rm -rf "${work:?}"' EXIT
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
	os=${target%/*} arch=${target#*/} ext=
	[ "$os" = windows ] && ext=.exe
	dir="$work/$os-$arch"
	mkdir "$dir"
	for name in jarvis gateway; do
		CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -o "$dir/$name$ext" \
			-ldflags "-s -w -X github.com/gustavoz65/jarvis-agent/internal/app.Version=$version -X main.version=$version" "./cmd/$name"
	done
	cp LICENSE NOTICE "$dir"
	tar -C "$dir" -czf "$out/jarvis_${os}_${arch}.tar.gz" .
done
cd "$out" && sha256sum jarvis_*.tar.gz >checksums.txt
