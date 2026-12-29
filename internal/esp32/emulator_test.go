package esp32

import (
	"bytes"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"go.bug.st/serial"
	"tinygo.org/x/espflasher/pkg/espflasher"
)

// wire makes a connection to the emulator look like a serial port.
type wire struct {
	net.Conn
	limit time.Duration
}

func (w *wire) Read(p []byte) (int, error) {
	if w.limit > 0 {
		_ = w.SetReadDeadline(time.Now().Add(w.limit))
	}
	n, err := w.Conn.Read(p)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return n, nil // as a serial port does
	}
	return n, err
}

func (w *wire) SetReadTimeout(t time.Duration) error { w.limit = t; return nil }
func (*wire) SetMode(*serial.Mode) error             { return nil }
func (*wire) Drain() error                           { return nil }
func (*wire) ResetInputBuffer() error                { return nil }
func (*wire) ResetOutputBuffer() error               { return nil }
func (*wire) SetDTR(bool) error                      { return nil }
func (*wire) SetRTS(bool) error                      { return nil }
func (*wire) Break(time.Duration) error              { return nil }
func (*wire) GetModemStatusBits() (*serial.ModemStatusBits, error) {
	return &serial.ModemStatusBits{}, nil
}

// TestFlashing writes the firmware into an emulated ESP32 through the program in its ROM.
func TestFlashing(t *testing.T) {
	image, err := os.ReadFile("firmware/emulator.bin")
	if err != nil {
		t.Skip("scripts/firmware.sh dev emulator makes the firmware for the emulator")
	}
	image = image[:128<<10] // the rest is written in the same way
	const size = 4 << 20
	file := filepath.Join(t.TempDir(), "flash.bin")
	if err := os.WriteFile(file, bytes.Repeat([]byte{0xa5}, size), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o666); err != nil { //nolint:gosec // the emulator runs as another user
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	name := "jarvis-test-" + rand.Text()
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() }) //nolint:gosec,noctx // the context of the test is over
	// In this mode the chip waits for a program instead of starting the one in the flash.
	emulator := exec.CommandContext(t.Context(), "docker", "run", "--rm", "--init", "--name", name, "--network", "host", "-v", file+":/flash.bin", "espressif/idf:v5.5.7",
		"qemu-system-xtensa", "-M", "esp32", "-m", "4M", "-display", "none", "-monitor", "none", "-drive", "file=/flash.bin,if=mtd,format=raw",
		"-global", "driver=esp32.gpio,property=strap_mode,value=0x0f", "-global", "driver=timer.esp32.timg,property=wdt_disable,value=true",
		"-serial", "tcp:"+l.Addr().String())
	var out bytes.Buffer
	emulator.Stdout, emulator.Stderr = &out, &out
	if err := emulator.Start(); err != nil {
		t.Fatal(err)
	}
	conn, err := l.Accept()
	if err != nil {
		t.Fatalf("%v\n%s", err, &out)
	}
	o := espflasher.DefaultOptions()
	o.SkipStub, o.FlashBaudRate = true, 0 // the emulator runs neither the helper program nor another speed, also with esptool
	o.SerialOpener = func(string, *serial.Mode) (serial.Port, error) { return &wire{Conn: conn}, nil }
	last := 0
	if err := flash("emulator", o, image, func(done, total int) { last = done * 100 / total }); err != nil {
		t.Fatalf("%v\n%s", err, &out)
	}
	if err := exec.CommandContext(t.Context(), "docker", "stop", "-t", "5", name).Run(); err != nil { //nolint:gosec // made above
		t.Fatal(err)
	}
	_ = emulator.Wait() // it was stopped
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if last != 100 || !bytes.Equal(got[settingsEnd:len(image)], image[settingsEnd:]) || !bytes.Equal(got[0x8000:settingsStart], image[0x8000:settingsStart]) {
		t.Errorf("the flash does not hold the firmware; progress %d%%", last)
	}
	if !bytes.Equal(got[settingsStart:settingsEnd], bytes.Repeat([]byte{0xa5}, settingsEnd-settingsStart)) {
		t.Error("the settings of the board were touched")
	}
}
