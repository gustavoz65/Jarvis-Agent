#!/bin/sh
# Compiles the firmware of firmware/esp32 in the image of Espressif, for `jarvis` to embed:
#   scripts/firmware.sh VERSION [CHIP...]
# The chip "emulator" makes an esp32 image for QEMU, with a network card instead of a radio.
#
#   scripts/firmware.sh -reuse VERSION DIRECTORY
# leaves in the directory a file with the firmware for a release. When nothing that makes it changed since the
# last release, it is the file of that release, and nothing is compiled.
set -eu
cd "$(dirname "$0")/.."
out=$PWD/internal/esp32/firmware

if [ "${1-}" = -reuse ]; then
	version=${2:?usage: scripts/firmware.sh -reuse VERSION DIRECTORY}
	dir=${3:?usage: scripts/firmware.sh -reuse VERSION DIRECTORY}
	file=firmware_$(git ls-tree -r HEAD firmware/esp32 scripts/firmware.sh | sha256sum | cut -c1-16).tar.gz
	mkdir -p "$dir"
	if gh release download --pattern "$file" --dir "$dir" --clobber; then
		echo "$file is that of the last release"
		exit
	fi
	scripts/firmware.sh "$version"
	cp LICENSE NOTICE "$out"
	tar -C "$out" -czf "$dir/$file" LICENSE NOTICE esp32.bin esp32c3.bin esp32s3.bin
	rm "$out/LICENSE" "$out/NOTICE"
	exit
fi

version=${1:?usage: scripts/firmware.sh VERSION [CHIP...]}
shift
[ $# -gt 0 ] || set -- esp32 esp32c3 esp32s3
for chip in "$@"; do
	target=$chip defaults=sdkconfig.defaults
	[ "$chip" = emulator ] && target=esp32 defaults="sdkconfig.defaults;sdkconfig.emulator"
	docker run --rm -v "$PWD/firmware/esp32:/src:ro" -v "$out:/out" espressif/idf:v5.5.7 sh -euc '
		cp -r /src /build && cd /build
		idf.py -DPROJECT_VER="$1" -DIDF_TARGET="$2" -DSDKCONFIG_DEFAULTS="$3" build
		cd build && python -m esptool --chip "$2" merge_bin --output merged.bin @flash_args
		install -m 644 merged.bin "/out/$4.bin"
	' sh "$version" "$target" "$defaults" "$chip"
done
