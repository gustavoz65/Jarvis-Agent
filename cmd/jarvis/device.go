package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/api"
	"github.com/gustavoz65/jarvis-agent/internal/app"
	"github.com/gustavoz65/jarvis-agent/internal/devices"
	"github.com/gustavoz65/jarvis-agent/internal/gateway"
)

const gatewayToken = "JARVIS_GATEWAY_TOKEN"

// devicesPath is the list of devices that this machine controls.
func devicesPath(env environment) string {
	if p, _ := env.lookup("JARVIS_GATEWAY_CONFIG"); p != "" {
		return p
	}
	return filepath.Join(filepath.Dir(env.settings.path), "devices.yaml")
}

// startDevices controls the devices of this machine's list while the program runs. When several run at
// the same time only one does it, and another takes over when that one ends.
func startDevices(ctx context.Context, env environment, base string, log *slog.Logger) (stop func(), err error) {
	path := devicesPath(env)
	drivers, err := gateway.LoadDrivers(path)
	if errors.Is(err, fs.ErrNotExist) {
		return func() {}, nil
	} else if err != nil {
		return nil, err
	}
	token, _ := env.lookup(gatewayToken)
	server, _ := env.lookup("JARVIS_URL")
	client, err := gateway.NewClient(base, token, server == "") // without a server, the other side is this process
	if err != nil {
		return nil, err
	}
	turn, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer turn.Close()
		for lock(turn) != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
		if err := gateway.New(client, drivers, app.Version, log).Run(ctx); err != nil {
			log.Error("the devices of this machine are not being controlled", "err", err)
		}
	}()
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second): // a command is still in progress; the server will call it unknown
		}
	}, nil
}

func deviceCommand(ctx context.Context, env environment, args []string) error {
	f := newFlags(env, "device")
	var board boardOptions
	f.StringVar(&board.port, "port", "", tr("port of the ESP32, when it is not found", "porta do ESP32, quando ele não é encontrado"))
	f.StringVar(&board.firmware, "firmware", "", tr("file to install in the ESP32", "arquivo para instalar no ESP32"))
	f.StringVar(&board.ca, "ca", "", tr("certificate of your own authority, for the ESP32 to trust", "certificado da sua própria autoridade, para o ESP32 confiar"))
	if err := f.Parse(args); err != nil {
		return err
	}
	args = f.Args()
	if len(args) > 1 && (args[0] == "remove" || args[0] == "remover") {
		return gateway.RemoveDevice(devicesPath(env), strings.Join(args[1:], " "))
	}
	adding := len(args) == 1 && (args[0] == "add" || args[0] == "novo")
	if len(args) > 0 && !adding {
		return errors.New(tr("\ndevice                the devices\ndevice add            connect one\ndevice remove NAME    forget one", "\ndevice                 os aparelhos\ndevice novo            conecta um\ndevice remover NOME    esquece um"))
	}
	r, err := reach(ctx, env)
	if err != nil {
		return err
	}
	defer r.close()
	w := &wizard{env: env, console: newConsole(env)}
	if adding {
		return w.addDevice(ctx, r, board)
	}
	all, err := listDevices(ctx, r)
	if err != nil {
		return err
	}
	if len(all) == 0 {
		w.say("%s", tr("  No device is connected. Use device add.", "  Nenhum aparelho conectado. Use device novo."))
	}
	for _, d := range all {
		w.say("  %s  %s", accent.Render(printable(d.Name)), muted.Render(actionNames(d.Actions)))
	}
	return nil
}

func listDevices(ctx context.Context, r *remote) ([]devices.Device, error) {
	var found struct{ Data []devices.Device }
	err := r.call(ctx, http.MethodGet, "/v1/devices", nil, &found)
	return found.Data, err
}

func actionNames(list []devices.Action) string {
	names := map[devices.Action]string{devices.PowerOn: tr("turn on", "ligar"), devices.TurnOn: tr("turn on", "ligar"), devices.TurnOff: tr("turn off", "desligar"),
		devices.Shutdown: tr("shut down", "desligar"), devices.Restart: tr("restart", "reiniciar"), devices.Query: tr("see if it is on", "ver se está ligado")}
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = names[a]
	}
	return strings.Join(out, ", ")
}

// addDevice asks about a device, stores it and shows that the agent sees it.
func (w *wizard) addDevice(ctx context.Context, r *remote, board boardOptions) error {
	w.options([]string{
		tr("This computer: shut it down and restart it.", "Este computador: desligar e reiniciar."),
		tr("Another computer of the network: turn it on from here.", "Outro computador da rede: ligar a partir daqui."),
		tr("A device that has an address on the network.", "Um aparelho que tem um endereço na rede."),
		tr("An ESP32, connected to this computer by USB now. Later it works alone, without this computer.", "Um ESP32, ligado agora no USB deste computador. Depois ele trabalha sozinho, sem este computador."),
	})
	choice, err := w.choose(ctx, tr("Which one?", "Qual?"), "1", "1", "2", "3", "4")
	if err != nil {
		return err
	}
	if choice == "4" {
		return w.addBoard(ctx, r, board)
	}
	host, _ := os.Hostname()
	suggested := map[string]string{"1": strings.ToLower(host), "2": "pc", "3": tr("light", "luz")}[choice]
	name, err := w.text(ctx, tr("Name you will call it by:", "Nome pelo qual você vai chamar:"), suggested)
	if err != nil {
		return err
	}
	fields := map[string]any{"name": name}
	switch choice {
	case "1":
		fields["driver"], fields["allow_shutdown"], fields["allow_restart"] = "host", true, true
	case "2":
		err = w.otherComputer(ctx, fields)
	case "3":
		fields["driver"] = "http"
		w.say("%s", tr("It must answer GET with {\"state\":\"on\"} or \"off\", and take a PUT with the same.", "Ele precisa responder ao GET com {\"state\":\"on\"} ou \"off\", e aceitar um PUT com o mesmo formato."))
		fields["url"], err = w.text(ctx, tr("Address, such as http://192.168.0.50/:", "Endereço, como http://192.168.0.50/:"), "")
	}
	if err != nil {
		return err
	}
	path := devicesPath(w.env)
	if err := gateway.AddDevice(path, fields); err != nil {
		return err
	}
	if err := w.registerMachine(ctx, r, host); err != nil {
		return err
	}
	stop, err := startDevices(ctx, w.env, r.base, slog.New(slog.DiscardHandler))
	if err != nil {
		return err
	}
	defer stop()
	seen := func() error {
		all, err := listDevices(ctx, r)
		if err == nil && !slices.ContainsFunc(all, func(d devices.Device) bool { return d.Name == name }) {
			err = errors.New(tr("it is stored, but another Jarvis that is open on this machine still has the old list; close it", "ele foi gravado, mas outro Jarvis aberto nesta máquina ainda usa a lista antiga; feche-o"))
		}
		return err
	}
	if err := eventually(ctx, 5*time.Second, seen); err != nil {
		return err
	}
	w.say(tr("\nStored in %s", "\nGravado em %s"), path)
	w.say(tr("Open a new conversation and ask for %s. This machine controls it while Jarvis is open here; `jarvis serve` keeps it running.",
		"Abra uma conversa nova e peça pelo nome: %s. Esta máquina controla o aparelho enquanto o Jarvis estiver aberto nela; `jarvis serve` deixa rodando."), printable(name))
	return nil
}

// registerMachine gets the token with which this machine takes commands, once.
func (w *wizard) registerMachine(ctx context.Context, r *remote, name string) error {
	if token, _ := w.env.lookup(gatewayToken); token != "" {
		return nil
	}
	if w.env.settings.locked != nil {
		return w.env.settings.locked
	}
	var g api.CreatedGateway
	err := r.call(ctx, http.MethodPost, "/v1/gateways", map[string]string{"name": name}, &g)
	if err != nil { // the name may be of an earlier installation of this machine
		if err = r.call(ctx, http.MethodPost, "/v1/gateways", map[string]string{"name": name + " " + uuid.NewString()[:4]}, &g); err != nil {
			return err
		}
	}
	values := maps.Clone(w.env.settings.values)
	values[gatewayToken] = g.Token
	if _, err := w.env.settings.save(values); err != nil {
		return err
	}
	w.env.settings.values[gatewayToken] = g.Token
	return nil
}

// probes are ports that computers usually answer on.
var probes = []string{"3389", "445", "22", "135", "139", "5900", "80", "443"}

func (w *wizard) otherComputer(ctx context.Context, fields map[string]any) error {
	w.say("%s", tr("The other computer must allow Wake-on-LAN, in its BIOS and in the options of its network card. Leave it on for now.", "O outro computador precisa ter o Wake-on-LAN ativado, na BIOS e nas opções da placa de rede. Deixe-o ligado por enquanto."))
	fields["driver"] = "computer"
	address, err := w.text(ctx, tr("Its address or name on the network, such as 192.168.0.10:", "Endereço ou nome dele na rede, como 192.168.0.10:"), "")
	if err != nil {
		return err
	}
	w.busy(tr("looking for it", "procurando"))
	mac, port := discover(ctx, address)
	w.rest()
	if port == "" {
		w.say("%s", tr("It answered on no usual port. One is needed to see that it is on: sharing files or remote desktop open one.", "Ele não respondeu em nenhuma porta comum. Uma é necessária para ver se ele está ligado: compartilhar arquivos ou a área de trabalho remota abre uma."))
	}
	if port, err = w.text(ctx, tr("Port that answers while it is on:", "Porta que responde enquanto ele está ligado:"), port); err != nil {
		return err
	}
	if mac, err = w.text(ctx, tr("Physical address (MAC) of its network card:", "Endereço físico (MAC) da placa de rede dele:"), mac); err != nil {
		return err
	}
	fields["probe"], fields["mac"] = net.JoinHostPort(address, port), strings.ReplaceAll(mac, "-", ":")
	return nil
}

// discover finds an open port and the physical address of a computer that is on.
func discover(ctx context.Context, address string) (mac, port string) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	found := make(chan string, len(probes))
	for _, p := range probes {
		go func() {
			conn, err := new(net.Dialer).DialContext(ctx, "tcp", net.JoinHostPort(address, p))
			if err != nil {
				p = ""
			} else {
				_ = conn.Close()
			}
			found <- p
		}()
	}
	open := map[string]bool{}
	for range probes {
		open[<-found] = true
	}
	for _, p := range slices.Backward(probes) {
		if open[p] {
			port = p
		}
	}
	addresses, err := net.DefaultResolver.LookupIPAddr(context.WithoutCancel(ctx), address)
	if err != nil {
		return "", port
	}
	// The attempts above made this machine learn the physical address, if both are on the same network.
	table := neighbours(context.WithoutCancel(ctx))
	for _, a := range addresses {
		if mac = findMAC(table, a.IP.String()); mac != "" {
			break
		}
	}
	return mac, port
}

func neighbours(ctx context.Context) string {
	if raw, err := os.ReadFile("/proc/net/arp"); err == nil {
		return string(raw)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	args := []string{"-a"}
	if runtime.GOOS == "darwin" {
		args = []string{"-an"}
	}
	out, _ := exec.CommandContext(ctx, "arp", args...).Output() //nolint:gosec // fixed words. Without an answer the user types the address
	return string(out)
}

var macPattern = regexp.MustCompile(`(?i)\b[0-9a-f]{1,2}([:-][0-9a-f]{1,2}){5}\b`)

// findMAC reads the table of any system: each line has an IP address and a physical one.
func findMAC(table, ip string) string {
	for line := range strings.Lines(table) {
		fields := strings.FieldsFunc(line, func(c rune) bool { return strings.ContainsRune(" \t()\r\n", c) })
		if !slices.Contains(fields, ip) {
			continue
		}
		mac := macPattern.FindString(line)
		if mac == "" {
			continue
		}
		parts := strings.FieldsFunc(mac, func(c rune) bool { return c == ':' || c == '-' })
		for i, p := range parts { // macOS drops the zeros at the left
			parts[i] = fmt.Sprintf("%02s", strings.ToLower(p))
		}
		if mac = strings.Join(parts, ":"); mac != "00:00:00:00:00:00" {
			return mac
		}
	}
	return ""
}
