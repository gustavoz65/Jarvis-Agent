package tests

import (
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/devices"
	"github.com/gustavoz65/jarvis-agent/internal/esp32"
	"github.com/gustavoz65/jarvis-agent/internal/testllm"
)

const outside = "10.0.2.2" // this machine, as the emulated board sees it

// secured puts HTTPS in front of the server, with an authority that only this test knows.
func secured(t *testing.T, base string) (address string, authority []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, IPAddresses: []net.IP{net.ParseIP(outside)}, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	raw, err := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	target, _ := url.Parse(base)
	s := httptest.NewUnstartedServer(httputil.NewSingleHostReverseProxy(target))
	s.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{raw}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}
	s.StartTLS()
	t.Cleanup(s.Close)
	_, port, _ := net.SplitHostPort(s.Listener.Addr().String())
	return "https://" + net.JoinHostPort(outside, port), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw})
}

func (s *system) post(path string, body, out any) {
	s.t.Helper()
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(s.t.Context(), "POST", s.base+path, bytes.NewReader(raw))
	for _, e := range s.env {
		if token, ok := strings.CutPrefix(e, "JARVIS_TOKEN="); ok {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		s.t.Fatalf("%s: %s", path, resp.Status)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		s.t.Fatal(err)
	}
}

// order gives a command to a device and waits for what was observed.
func (s *system) order(device string, a devices.Action) devices.Command {
	s.t.Helper()
	var c devices.Command
	s.post("/v1/devices/commands", map[string]any{"device": device, "action": a}, &c)
	until(s.t, fmt.Sprintf("%s of %s", a, device), func() bool { s.get("/v1/devices/commands/"+c.ID.String(), &c); return c.Status.Final() })
	return c
}

// connected puts a cable between the emulator and who configures it, one at a time. As with a real board,
// what is sent while it starts gets lost: the emulated port would stop working for good.
func connected(t *testing.T, emulator string, screen io.Writer) string {
	t.Helper()
	var board net.Conn
	until(t, "the emulator", func() (ok bool) {
		var err error
		board, err = net.Dial("tcp", emulator)
		return err == nil
	})
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = board.Close(), l.Close() })
	var mu sync.Mutex
	var person net.Conn
	awake := false
	go func() {
		lines := bufio.NewReader(board)
		for {
			line, err := lines.ReadString('\n')
			_, _ = io.WriteString(screen, line)
			mu.Lock()
			if strings.HasPrefix(line, "rst:") {
				awake = false
			} else if strings.Contains(line, "@{") {
				awake = true
			}
			if person != nil {
				_, _ = person.Write([]byte(line)) // whoever left does not listen
			}
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			person = c
			mu.Unlock()
			b := make([]byte, 4096)
			for n := 0; err == nil; n, err = c.Read(b) {
				mu.Lock()
				listens := awake
				mu.Unlock()
				if listens {
					_, _ = board.Write(b[:n])
				}
			}
			_ = c.Close()
		}
	}()
	return l.Addr().String()
}

// TestESP32 runs the real firmware in the emulator of the manufacturer, against the real server.
func TestESP32(t *testing.T) {
	image, err := os.ReadFile("../internal/esp32/firmware/emulator.bin")
	if err != nil {
		t.Skip("scripts/firmware.sh dev emulator makes the firmware for the emulator")
	}
	dir := t.TempDir()
	flash := filepath.Join(dir, "flash.bin")
	if err := os.WriteFile(flash, append(image, bytes.Repeat([]byte{0xff}, 4<<20-len(image))...), 0o600); err != nil {
		t.Fatal(err)
	}
	s, _ := setup(t, func(r testllm.Request) testllm.Reply {
		if r.Last().Role == "tool" {
			return testllm.Say("%s", r.Last().Content)
		}
		return testllm.Use("device_turn_on", map[string]any{"device": "lamp"})
	})
	api := s.start("api")
	s.start("worker")
	until(t, "the API", func() bool { return s.get("/v1/me", nil) == 200 })
	address, authority := secured(t, s.base)

	direct := freeAddr(t)
	name := "jarvis-test-" + strings.ReplaceAll(direct, ":", "-")
	emulator := exec.CommandContext(t.Context(), "docker", "run", "--rm", "--init", "--name", name, "--network", "host", "-v", dir+":/board", "espressif/idf:v5.5.7",
		"qemu-system-xtensa", "-M", "esp32", "-m", "4M", "-display", "none", "-monitor", "none", "-drive", "file=/board/flash.bin,if=mtd,format=raw",
		"-global", "driver=timer.esp32.timg,property=wdt_disable,value=true", "-nic", "user,model=open_eth", "-serial", "tcp:"+direct+",server=on,wait=off")
	screen := &logs{}
	emulator.Stdout, emulator.Stderr = screen, screen
	if err := emulator.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "--force", name).Run()
		_ = emulator.Wait()
		if t.Failed() {
			t.Logf("--- emulator\n%s", screen)
		}
	})
	cable := connected(t, direct, screen)
	ask := func() (esp32.Status, *esp32.Board) {
		t.Helper()
		b, err := esp32.Open(t.Context(), "tcp://"+cable)
		if err != nil {
			t.Fatal(err)
		}
		status, err := b.Status(t.Context())
		if err != nil {
			t.Fatalf("%v", err)
		}
		return status, b
	}
	status, board := ask()
	if status.Chip != "esp32" || status.Ready {
		t.Errorf("a new board: %+v", status)
	}

	// A computer that turns on when the packet of Wake-on-LAN arrives.
	wol, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer wol.Close()
	service := freeAddr(t)
	go func() {
		packet := make([]byte, 200)
		n, _, err := wol.ReadFrom(packet)
		if mac := []byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}; err != nil || !bytes.Equal(packet[:n], append(bytes.Repeat([]byte{0xff}, 6), bytes.Repeat(mac, 16)...)) {
			return
		}
		if l, err := net.Listen("tcp", service); err == nil {
			defer l.Close()
			<-t.Context().Done()
		}
	}()
	seen := func(address string) string {
		_, port, _ := net.SplitHostPort(address)
		return net.JoinHostPort(outside, port)
	}
	pin, button := 26, 27
	var made struct{ ID, Token string }
	s.post("/v1/gateways", map[string]string{"name": "board"}, &made)
	settings := esp32.Settings{Server: address, Token: made.Token, CA: string(authority), Devices: []esp32.Device{
		{Name: "lâmpada", Type: esp32.Relay, Pin: &pin},
		{Name: "pc", Type: esp32.Computer, MAC: "aa:bb:cc:dd:ee:ff", Broadcast: seen(wol.LocalAddr().String()), Probe: seen(service)},
		{Name: "server", Type: esp32.Computer, Pin: &button, Probe: seen(strings.TrimPrefix(s.base, "http://"))},
	}}
	settings.WiFi.SSID = "home"
	online := func() bool {
		status, err := board.Status(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return status.Server == "online"
	}
	wrong := settings
	wrong.Server = "http://example.com"
	if err := board.Set(t.Context(), wrong); err == nil || !strings.Contains(err.Error(), "https") {
		t.Errorf("the token would travel in the clear: %v", err)
	}
	if err := board.Set(t.Context(), settings); err != nil {
		t.Fatal(err)
	}
	until(t, "the board to come online", online)

	for _, step := range []struct {
		device string
		action devices.Action
		status devices.CommandStatus
		state  devices.State
	}{
		{"lâmpada", devices.Query, devices.Succeeded, devices.Off},
		{"lâmpada", devices.TurnOn, devices.Succeeded, devices.On},
		{"lâmpada", devices.Query, devices.Succeeded, devices.On},
		{"lâmpada", devices.TurnOff, devices.Succeeded, devices.Off},
		{"pc", devices.PowerOn, devices.Succeeded, devices.On},
		{"server", devices.PowerOn, devices.Succeeded, devices.On}, // it was already on, so the button stays alone
	} {
		c := s.order(step.device, step.action)
		t.Logf("%s %s: %s, %s: %s", step.device, step.action, c.Status, c.State, c.Detail)
		if c.Status != step.status || c.State != step.state {
			t.Errorf("%s %s: %+v", step.device, step.action, c)
		}
	}

	api.stop(t)
	until(t, "the board to miss the server", func() bool { return !online() })
	s.start("api")
	until(t, "the board to come back", online)

	req, _ := http.NewRequestWithContext(t.Context(), "DELETE", s.base+"/v1/gateways/"+made.ID, nil)
	req.Header.Set("Authorization", "Bearer "+strings.TrimPrefix(s.env[len(s.env)-1], "JARVIS_TOKEN="))
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 204 {
		t.Fatalf("revoking: %v %v", resp, err)
	}
	until(t, "the board to notice that its token was revoked", func() bool { status, _ := board.Status(t.Context()); return status.Server == "token refused" })
	board.Close()

	// The same, as a person does it.
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, authority, 0o600); err != nil {
		t.Fatal(err)
	}
	out := s.cli(strings.Join([]string{"4", address, "home", "secret password", "1", "lamp", "26", "n", "none", "n"}, "\n")+"\n", "device", "-port", "tcp://"+cable, "-ca", ca, "add")
	if !strings.Contains(out, "This board already controls: lâmpada, pc, server") || !strings.Contains(out, "lamp  see if it is on, turn on, turn off") || strings.Contains(out, "secret password") {
		t.Errorf("setting up by the command: %s", out)
	}
	if out := s.cli("turn on the lamp\ny\n/quit\n"); !strings.Contains(out, `"status":"succeeded"`) && !strings.Contains(out, "succeeded") {
		t.Errorf("the agent and the lamp: %s", out)
	}
}
