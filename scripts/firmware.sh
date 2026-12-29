#!/bin/sh
# Compiles the firmware of firmware/esp32 in the image of Espressif, for `jarvis` to embed:
#   scripts/firmware.sh VERSION [CHIP...]
# The chip "emulator" makes an esp32 image for QEMU, with a network card instead of a radio.
set -eu
cd "$(dirname "$0")/.."
version=${1:?usage: scripts/firmware.sh VERSION [CHIP...]}
shift
[ $# -gt 0 ] || set -- esp32 esp32c3 esp32s3
out=$PWD/internal/esp32/firmware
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
