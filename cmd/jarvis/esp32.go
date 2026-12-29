package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/api"
	"github.com/gustavoz65/jarvis-agent/internal/app"
	"github.com/gustavoz65/jarvis-agent/internal/devices"
	"github.com/gustavoz65/jarvis-agent/internal/esp32"
)

// boardOptions are flags of `jarvis device`, for what cannot be found out.
type boardOptions struct{ port, firmware, ca string }

// addBoard sets up an ESP32 that is connected by USB. Afterwards it needs only power and Wi-Fi: it
// calls the server by itself.
func (w *wizard) addBoard(ctx context.Context, r *remote, o boardOptions) error {
	s := esp32.Settings{Server: r.base}
	if u, err := url.Parse(r.base); err != nil || u.Hostname() == "localhost" || strings.HasPrefix(u.Hostname(), "127.") {
		w.say("%s", tr("The ESP32 calls the server through the network, and this Jarvis only serves this computer. docs/ESP32.md shows how to run it on a server.",
			"O ESP32 chama o servidor pela rede, e este Jarvis só atende este computador. O docs/ESP32.md mostra como rodar num servidor."))
		if s.Server, err = w.text(ctx, tr("Address of the server for the ESP32, such as https://jarvis.example.com:", "Endereço do servidor para o ESP32, como https://jarvis.exemplo.com:"), ""); err != nil {
			return err
		}
	}
	if o.ca != "" {
		raw, err := os.ReadFile(o.ca)
		if err != nil {
			return err
		}
		s.CA = string(raw)
	}
	port, err := w.boardPort(ctx, o.port)
	if err != nil {
		return err
	}
	b, status, err := w.prepareBoard(ctx, port, o.firmware)
	if err != nil {
		return err
	}
	defer func() { b.Close() }()
	if len(status.Devices) > 0 {
		w.say(tr("This board already controls: %s. What you say now replaces it.", "Esta placa já controla: %s. O que você disser agora substitui."), printable(strings.Join(status.Devices, ", ")))
	}
	if err := w.boardWiFi(ctx, &s); err != nil {
		return err
	}
	for more := true; more; {
		d, err := w.boardDevice(ctx, status.Chip, s.Devices)
		if err != nil {
			return err
		}
		s.Devices = append(s.Devices, d)
		if more, err = w.yes(ctx, tr("Does it control something else?", "Ela controla mais alguma coisa?"), false); err != nil {
			return err
		}
	}
	if s.Token, err = boardToken(ctx, r, "ESP32 "+status.ID); err != nil {
		return err
	}
	for {
		if err := b.Set(ctx, s); err != nil {
			return fmt.Errorf(tr("the board refused the settings: %w", "a placa recusou a configuração: %w"), err)
		}
		status, err := w.awaitBoard(ctx, b)
		if err != nil {
			return err
		}
		if status.Server == "online" {
			break
		}
		w.failed(fmt.Errorf(tr("Wi-Fi: %s. Server: %s", "Wi-Fi: %s. Servidor: %s"), status.Network, status.Server))
		again, err := w.yes(ctx, tr("Type the Wi-Fi again? Otherwise the board keeps trying with this one.", "Digitar o Wi-Fi de novo? Senão a placa continua tentando com este."), !strings.HasPrefix(status.Network, "connected"))
		if err != nil || !again {
			return err
		}
		if err := w.boardWiFi(ctx, &s); err != nil {
			return err
		}
	}
	all, err := listDevices(ctx, r)
	if err != nil {
		return err
	}
	for _, d := range s.Devices {
		if i := slices.IndexFunc(all, func(x devices.Device) bool { return x.Name == d.Name }); i >= 0 {
			w.say("  %s  %s", accent.Render(printable(d.Name)), muted.Render(actionNames(all[i].Actions)))
		}
	}
	w.say("%s", tr("The board is on the network and talks to the server. Now it only needs power: any USB charger will do.\nOpen a new conversation and ask by name.",
		"A placa está na rede e fala com o servidor. Agora ela só precisa de energia: qualquer carregador USB serve.\nAbra uma conversa nova e peça pelo nome."))
	return nil
}

func (w *wizard) boardPort(ctx context.Context, port string) (string, error) {
	if port != "" {
		return port, nil
	}
	ports, err := esp32.Ports()
	if err != nil {
		return "", err
	}
	switch len(ports) {
	case 0:
		return "", errors.New(tr("no board was found on USB. Some cables only charge, so try another; on Windows the board may need the CP210x or CH340 driver",
			"nenhuma placa foi encontrada no USB. Alguns cabos só carregam, então tente outro; no Windows a placa pode precisar do driver CP210x ou CH340"))
	case 1:
		return ports[0], nil
	}
	w.options(ports)
	numbers := make([]string, len(ports))
	for i := range ports {
		numbers[i] = strconv.Itoa(i + 1)
	}
	choice, err := w.choose(ctx, tr("Which port is the ESP32?", "Em qual porta está o ESP32?"), numbers[len(numbers)-1], numbers...)
	if err != nil {
		return "", err
	}
	i, _ := strconv.Atoi(choice)
	return ports[i-1], nil
}

// prepareBoard connects to a board, installing the firmware when it has none or an old one.
func (w *wizard) prepareBoard(ctx context.Context, port, file string) (*esp32.Board, esp32.Status, error) {
	var image []byte
	if file != "" {
		var err error
		if image, err = os.ReadFile(file); err != nil {
			return nil, esp32.Status{}, err
		}
	}
	connect := func() (*esp32.Board, esp32.Status, error) {
		b, err := esp32.Open(ctx, port)
		if err != nil {
			return nil, esp32.Status{}, err
		}
		w.busy(tr("talking to the board", "falando com a placa"))
		s, err := b.Status(ctx)
		w.rest()
		if err != nil {
			b.Close()
		}
		return b, s, err
	}
	b, status, err := connect()
	question := tr("There is a newer program for this board. Install it? Its settings stay.", "Há um programa mais novo para esta placa. Instalar? A configuração dela fica.")
	switch {
	case err == nil && image == nil && (status.Version == app.Version || app.Version == "dev"):
		return b, status, nil
	case errors.Is(err, esp32.ErrSilent):
		question = tr("This board does not have the program of Jarvis. Install it? The program that is there now is erased.", "Esta placa não tem o programa do Jarvis. Instalar? O programa que está nela agora é apagado.")
	case err != nil:
		return nil, status, err
	}
	install, askErr := w.yes(ctx, question, true)
	if askErr != nil || !install {
		if askErr == nil && err == nil {
			return b, status, nil
		}
		return nil, status, errors.Join(err, askErr)
	}
	if err == nil {
		b.Close()
	}
	w.busy(tr("installing", "instalando"))
	err = esp32.Flash(port, image, func(done, total int) {
		w.relabel(fmt.Sprintf("%s %d%%", tr("installing", "instalando"), done*100/max(total, 1)))
	})
	w.rest()
	if errors.Is(err, esp32.ErrNoFirmware) {
		return nil, status, fmt.Errorf(tr("%w. Install a released version of jarvis, or compile it with scripts/firmware.sh and use `jarvis device -firmware FILE add`",
			"%w. Instale uma versão publicada do jarvis, ou compile com scripts/firmware.sh e use `jarvis device -firmware ARQUIVO novo`"), err)
	} else if err != nil {
		return nil, status, err
	}
	return connect()
}

func (w *wizard) boardWiFi(ctx context.Context, s *esp32.Settings) (err error) {
	w.say("%s", tr("The ESP32 only sees 2.4 GHz networks. The password is stored in the board, not here.", "O ESP32 só enxerga redes de 2,4 GHz. A senha fica gravada na placa, e não aqui."))
	if s.WiFi.SSID, err = w.text(ctx, tr("Name of the Wi-Fi:", "Nome do Wi-Fi:"), s.WiFi.SSID); err != nil {
		return err
	}
	s.WiFi.Password, err = w.secret(ctx, tr("Password of the Wi-Fi: ", "Senha do Wi-Fi: "))
	return err
}

// boardPins are free on the usual boards of each chip, and stay quiet while it starts.
var boardPins = map[string][3]int{"esp32": {26, 27, 34}, "esp32c3": {4, 5, 3}, "esp32s3": {4, 5, 6}}

func (w *wizard) boardDevice(ctx context.Context, chip string, others []esp32.Device) (d esp32.Device, err error) {
	w.options([]string{
		tr("A relay: a light, a fan, anything with a plug.", "Um relé: luz, ventilador, qualquer coisa de tomada."),
		tr("A computer: turn it on, and turn it off if the board is wired to its power button.", "Um computador: ligar, e desligar se a placa estiver ligada no botão dele."),
	})
	choice, err := w.choose(ctx, tr("What does it control?", "O que ela controla?"), "1", "1", "2")
	if err != nil {
		return d, err
	}
	d.Type = map[string]string{"1": esp32.Relay, "2": esp32.Computer}[choice]
	suggested := map[string]string{"1": tr("light", "luz"), "2": "pc"}[choice]
	for {
		if d.Name, err = w.text(ctx, tr("Name you will call it by:", "Nome pelo qual você vai chamar:"), suggested); err != nil {
			return d, err
		}
		if !slices.ContainsFunc(others, func(x esp32.Device) bool { return strings.EqualFold(x.Name, d.Name) }) {
			break
		}
		w.say("%s", tr("That name is already used.", "Esse nome já está em uso."))
	}
	var free []int
	for _, p := range boardPins[chip] {
		if !slices.ContainsFunc(others, func(x esp32.Device) bool { return x.Pin != nil && *x.Pin == p || x.Sense != nil && *x.Sense == p }) {
			free = append(free, p)
		}
	}
	none := tr("none", "nenhum")
	if d.Type == esp32.Relay {
		def := ""
		if len(free) > 0 {
			def = strconv.Itoa(free[0])
		}
		if d.Pin, err = w.pin(ctx, tr("Number of the pin (GPIO) of the relay:", "Número do pino (GPIO) do relé:"), def); err != nil {
			return d, err
		}
		if d.ActiveLow, err = w.yes(ctx, tr("Does the relay turn on when the pin is at 0 V? Most blue modules do.", "O relé liga quando o pino está em 0 V? A maioria dos módulos azuis é assim."), true); err != nil {
			return d, err
		}
		d.Sense, err = w.pin(ctx, tr("Pin of a sensor that sees the device on:", "Pino de um sensor que vê o aparelho ligado:"), none)
		return d, err
	}
	fields := map[string]any{}
	if err := w.otherComputer(ctx, fields); err != nil {
		return d, err
	}
	d.MAC, d.Probe = fields["mac"].(string), fields["probe"].(string)
	w.say("%s", tr("A transistor or optocoupler across the two pins of its power button also turns it off. docs/ESP32.md has the drawing.", "Um transistor ou optoacoplador nos dois pinos do botão de ligar também desliga ele. O desenho está em docs/ESP32.md."))
	if d.Pin, err = w.pin(ctx, tr("Pin wired to its power button:", "Pino ligado ao botão dele:"), none); err != nil || d.Pin == nil {
		return d, err
	}
	d.Sense, err = w.pin(ctx, tr("Pin wired to its power light:", "Pino ligado à luz de energia dele:"), none)
	return d, err
}

func (w *wizard) pin(ctx context.Context, question, def string) (*int, error) {
	for {
		answer, err := w.text(ctx, question, def)
		if err != nil || answer == tr("none", "nenhum") {
			return nil, err
		}
		n, err := strconv.Atoi(strings.TrimPrefix(strings.ToUpper(answer), "GPIO"))
		if err == nil && n >= 0 {
			return &n, nil
		}
		w.say("%s", tr("Type a number, such as 26.", "Digite um número, como 26."))
	}
}

// boardToken makes the token of a board. The one it had before stops working.
func boardToken(ctx context.Context, r *remote, name string) (string, error) {
	var found struct{ Data []devices.Gateway }
	if err := r.call(ctx, http.MethodGet, "/v1/gateways", nil, &found); err != nil {
		return "", err
	}
	for _, g := range found.Data {
		if g.Name == name {
			if err := r.call(ctx, http.MethodDelete, "/v1/gateways/"+g.ID.String(), nil, nil); err != nil {
				return "", err
			}
		}
	}
	var made api.CreatedGateway
	err := r.call(ctx, http.MethodPost, "/v1/gateways", map[string]string{"name": name}, &made)
	return made.Token, err
}

// awaitBoard waits until the board reached the server, or found out that it cannot.
func (w *wizard) awaitBoard(ctx context.Context, b *esp32.Board) (last esp32.Status, err error) {
	w.busy(tr("the board is connecting", "a placa está se conectando"))
	defer w.rest()
	refused := 0
	for deadline := time.Now().Add(45 * time.Second); time.Now().Before(deadline); {
		if last, err = b.Status(ctx); err != nil {
			return last, err
		}
		if last.Network == "password refused" || last.Network == "network not found" {
			refused++ // it also happens once with a weak signal
		}
		if last.Server == "online" || refused > 3 || strings.HasPrefix(last.Server, "answered 4") || last.Server == "token refused" {
			return last, nil
		}
		select {
		case <-ctx.Done():
			return last, context.Cause(ctx)
		case <-time.After(2 * time.Second):
		}
	}
	return last, nil
}
