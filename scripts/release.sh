#!/bin/sh
# Builds the files of a release: scripts/release.sh VERSION [DIRECTORY [TARGET...]]
# A target is a system and a processor, as in linux/amd64. Without any, all of them.
set -eu
cd "$(dirname "$0")/.."
version=${1:?usage: scripts/release.sh VERSION [DIRECTORY [TARGET...]]}
out=${2:-dist}
[ $# -lt 2 ] || shift
shift
[ $# -gt 0 ] || set -- linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64
mkdir -p "$out"
out=$(cd "$out" && pwd)
work=$(mktemp -d)
trap 'rm -rf "${work:?}"' EXIT

# Who distributes the programs must pass on the licenses of what is inside them.
echo "Go $(go env GOVERSION) $(go env GOROOT)" >"$work/modules"
for os in linux darwin windows; do
	GOOS=$os go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/jarvis ./cmd/gateway >>"$work/modules"
done
sort -u "$work/modules" | while read -r name release dir; do
	found=$(find "$dir" -maxdepth 1 -type f ! -name '*.go' \( -iname 'licen[sc]e*' -o -iname 'copying*' -o -iname 'notice*' -o -iname 'patents*' \) | sort)
	[ "$found" ] || { echo "$name has no license file" >&2; exit 1; }
	echo "$found" | while read -r file; do printf '==== %s %s: %s\n\n' "$name" "$release" "$(basename "$file")"; cat "$file"; printf '\n\n'; done
done >"$work/THIRD_PARTY_LICENSES"

for target in "$@"; do
	os=${target%/*} arch=${target#*/} ext=
	[ "$os" = windows ] && ext=.exe
	dir="$work/$os-$arch"
	mkdir "$dir"
	for name in jarvis gateway; do
		CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -o "$dir/$name$ext" \
			-ldflags "-s -w -X github.com/gustavoz65/jarvis-agent/internal/app.Version=$version -X main.version=$version" "./cmd/$name"
	done
	cp LICENSE NOTICE "$work/THIRD_PARTY_LICENSES" "$dir"
	tar -C "$dir" -czf "$out/jarvis_${os}_${arch}.tar.gz" .
done
cd "$out" && sha256sum jarvis_*.tar.gz >checksums.txt
