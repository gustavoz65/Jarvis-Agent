package esp32

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"tinygo.org/x/espflasher/pkg/espflasher"
)

//go:embed firmware
var embedded embed.FS

// ErrNoFirmware means that this program was compiled without the firmware.
var ErrNoFirmware = errors.New("this copy of jarvis does not bring the firmware")

// The firmware comes as one image of the whole flash. The settings of the board are in the gap between
// these addresses, which an update leaves alone.
const (
	settingsStart = 0x9000
	settingsEnd   = 0xf000
)

// Flash installs the firmware for the chip at the port. image replaces the one that this program brings.
func Flash(port string, image []byte, progress func(done, total int)) error {
	return flash(port, espflasher.DefaultOptions(), image, progress)
}

func flash(port string, o *espflasher.FlasherOptions, image []byte, progress func(done, total int)) error {
	f, err := espflasher.New(port, o)
	if err != nil {
		return fmt.Errorf("the board did not enter the mode that takes a program; hold its BOOT button while this starts: %w", err)
	}
	defer f.Close()
	if image == nil {
		chip := strings.ToLower(strings.ReplaceAll(f.ChipName(), "-", ""))
		image, err = embedded.ReadFile("firmware/" + chip + ".bin")
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%w for the %s", ErrNoFirmware, f.ChipName())
		} else if err != nil {
			return err
		}
	}
	start, _ := f.BootloaderFlashOffset()
	if len(image) <= settingsEnd || image[start] != 0xe9 {
		return fmt.Errorf("that is not a firmware for the %s", f.ChipName())
	}
	parts := []espflasher.ImagePart{{Data: image[start:settingsStart], Offset: start}, {Data: image[settingsEnd:], Offset: settingsEnd}}
	if err := f.FlashImages(parts, progress); err != nil {
		return fmt.Errorf("writing the firmware: %w", err)
	}
	f.Reset()
	return nil
}
