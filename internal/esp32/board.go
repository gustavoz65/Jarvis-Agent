// Package esp32 installs and sets up the firmware of firmware/esp32 through the USB cable of a board.
package esp32

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"go.bug.st/serial"
)

// Kinds of device that the firmware knows.
const (
	Relay    = "relay"
	Computer = "computer"
)

// Settings is everything a board needs to work by itself. It is stored in the board and never read back.
type Settings struct {
	WiFi struct {
		SSID     string `json:"ssid"`
		Password string `json:"password,omitempty"`
	} `json:"wifi"`
	Server  string   `json:"server"`
	Token   string   `json:"token"`
	CA      string   `json:"ca,omitempty"` // PEM of a private certificate authority
	Devices []Device `json:"devices"`
}

// Device is what a board controls. The pins are numbers of the chip.
type Device struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	Pin       *int   `json:"pin,omitempty"` // of the relay, or of the power button of a computer
	ActiveLow bool   `json:"active_low,omitempty"`
	Sense     *int   `json:"sense,omitempty"` // is high while the device has power
	MAC       string `json:"mac,omitempty"`
	Broadcast string `json:"broadcast,omitempty"`
	Probe     string `json:"probe,omitempty"` // answers while the computer is on
}

// Status is what a board says about itself.
type Status struct {
	OK       bool     `json:"ok"`
	Error    string   `json:"error"`
	Firmware string   `json:"firmware"`
	Version  string   `json:"version"`
	Chip     string   `json:"chip"`
	ID       string   `json:"id"`
	Ready    bool     `json:"ready"`
	Network  string   `json:"network"`
	Server   string   `json:"server"`
	Devices  []string `json:"devices"`
}

// ErrSilent means that nothing at the port speaks as this firmware does.
var ErrSilent = errors.New("the board did not answer")

// Board is a board at the other end of a cable.
type Board struct {
	port  io.ReadWriteCloser
	lines chan string
}

const speed = 115200

// Ports lists where a board may be connected.
func Ports() ([]string, error) { return serial.GetPortsList() }

// Open connects to a port of this machine, or to tcp://host:port for a cable that a program shares on
// the network.
func Open(ctx context.Context, name string) (*Board, error) {
	port, err := open(ctx, name)
	if err != nil {
		return nil, err
	}
	b := &Board{port: port, lines: make(chan string, 100)}
	go func() {
		defer close(b.lines)
		in := bufio.NewScanner(port)
		in.Buffer(nil, 1<<16)
		for in.Scan() {
			// The mark separates answers from the log of the board.
			if _, line, ok := strings.Cut(in.Text(), "@{"); ok {
				select {
				case b.lines <- "{" + line:
				default: // nobody asked
				}
			}
		}
	}()
	return b, nil
}

func open(ctx context.Context, name string) (io.ReadWriteCloser, error) {
	if address, ok := strings.CutPrefix(name, "tcp://"); ok {
		return new(net.Dialer).DialContext(ctx, "tcp", address)
	}
	// With both lines off, the circuit that restarts a board for programming leaves it alone.
	p, err := serial.Open(name, &serial.Mode{BaudRate: speed, InitialStatusBits: &serial.ModemOutputBits{}})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return p, nil
}

// Close lets others use the port.
func (b *Board) Close() { _ = b.port.Close() }

// Status asks a board how it is. A board that is starting takes some seconds to answer.
func (b *Board) Status(ctx context.Context) (Status, error) {
	return b.ask(ctx, "status", func(s Status) bool { return s.Firmware == "jarvis-esp32" })
}

// Set stores the settings, after which the board restarts with them.
func (b *Board) Set(ctx context.Context, s Settings) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	got, err := b.ask(ctx, "set "+string(raw), func(s Status) bool { return s.Firmware == "" })
	if err == nil && !got.OK {
		err = errors.New(got.Error)
	}
	return err
}

const (
	attempts = 5
	patience = 2 * time.Second
)

func (b *Board) ask(ctx context.Context, line string, mine func(Status) bool) (Status, error) {
	for range attempts {
		// The empty line ends whatever was half typed at the other side.
		if _, err := io.WriteString(b.port, "\n"+line+"\n"); err != nil {
			return Status{}, err
		}
		again := time.After(patience)
		for waiting := true; waiting; {
			select {
			case <-ctx.Done():
				return Status{}, context.Cause(ctx)
			case <-again:
				waiting = false
			case raw, open := <-b.lines:
				if !open {
					return Status{}, errors.New("the cable was disconnected")
				}
				var s Status
				if json.Unmarshal([]byte(raw), &s) == nil && mine(s) {
					return s, nil
				}
			}
		}
	}
	return Status{}, ErrSilent
}
