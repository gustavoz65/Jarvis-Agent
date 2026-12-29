package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/gustavoz65/jarvis-agent/internal/llm"
	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
	"github.com/gustavoz65/jarvis-agent/internal/tools/filesystem"
)

func pngOf(t *testing.T, p image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, p); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func noise(w, h int) *image.RGBA {
	p := image.NewRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // pixels
	for i := range p.Pix {
		p.Pix[i] = byte(r.Uint32())
	}
	return p
}

func TestPicturesAreSmallBeforeTheyLeave(t *testing.T) {
	// The top left corner is red. The other pixels are transparent, which becomes white.
	corner := image.NewNRGBA(image.Rect(10, 10, 410, 210))
	for y := 10; y < 110; y++ {
		for x := 10; x < 110; x++ {
			corner.Set(x, y, color.NRGBA{255, 0, 0, 255})
		}
	}
	var plain bytes.Buffer
	if err := jpeg.Encode(&plain, corner, nil); err != nil {
		t.Fatal(err)
	}
	// A phone held on its side writes how to turn the picture, and where it was taken.
	exif := append([]byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00"), "GPS-23.5"...)
	turned := append([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0, byte(len(exif) + 2)}, append(exif, plain.Bytes()[2:]...)...)
	if _, err := jpeg.Decode(bytes.NewReader(turned)); err != nil {
		t.Fatal(err)
	}
	var still bytes.Buffer
	if err := gif.Encode(&still, corner, nil); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		raw            []byte
		w, h           int
		redX, redY     int
		whiteX, whiteY int
	}{
		"transparent": {pngOf(t, corner), 400, 200, 20, 20, 380, 180},
		"gif":         {still.Bytes(), 400, 200, 20, 20, 0, 0},
		"turned":      {turned, 200, 400, 180, 20, 0, 0},
		"huge":        {pngOf(t, noise(1800, 900)), 0, 0, 0, 0, 0, 0},
	} {
		small, err := prepare(c.raw)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		p, kind, err := image.Decode(bytes.NewReader(small))
		if err != nil || kind != "jpeg" || len(small) > maxInline || bytes.Contains(small, []byte("GPS")) {
			t.Errorf("%s: %s of %d bytes, %v", name, kind, len(small), err)
			continue
		}
		size := p.Bounds().Size()
		if name == "huge" {
			if size.X > maxSide || size.X/size.Y != 2 {
				t.Errorf("huge became %v", size)
			}
			continue
		}
		if size != image.Pt(c.w, c.h) {
			t.Errorf("%s: %v, want %d×%d", name, size, c.w, c.h)
		}
		if r, g, _, _ := p.At(c.redX, c.redY).RGBA(); r>>8 < 200 || g>>8 > 60 {
			t.Errorf("%s: the red corner is not at %d,%d", name, c.redX, c.redY)
		}
		if _, g, _, _ := p.At(c.whiteX, c.whiteY).RGBA(); c.whiteX > 0 && g>>8 < 200 {
			t.Errorf("%s: transparent did not become white", name)
		}
	}
	bomb := pngOf(t, image.NewGray(image.Rect(0, 0, 9, 9))) // a small file that says it is 90000×90000
	copy(bomb[16:], "\x00\x01\x5f\x90\x00\x01\x5f\x90")
	binary.BigEndian.PutUint32(bomb[29:], crc32.ChecksumIEEE(bomb[12:29]))
	for name, raw := range map[string][]byte{"text": []byte("hello"), "cut": pngOf(t, corner)[:200], "bomb": bomb} {
		if _, err := prepare(raw); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestEveryWayOfHoldingACamera(t *testing.T) {
	// a b c
	// d e f
	p := image.NewGray(image.Rect(5, 5, 8, 7))
	copy(p.Pix, "abcdef")
	for o, want := range map[int]string{1: "abc/def", 2: "cba/fed", 3: "fed/cba", 4: "def/abc", 5: "ad/be/cf", 6: "da/eb/fc", 7: "fc/eb/da", 8: "cf/be/ad"} {
		out := upright(p, o)
		var rows []string
		for y := out.Bounds().Min.Y; y < out.Bounds().Max.Y; y++ {
			row := ""
			for x := out.Bounds().Min.X; x < out.Bounds().Max.X; x++ {
				row += string(rune(color.GrayModel.Convert(out.At(x, y)).(color.Gray).Y))
			}
			rows = append(rows, row)
		}
		if got := strings.Join(rows, "/"); got != want {
			t.Errorf("%d: %s, want %s", o, got, want)
		}
	}
}

type model struct{ seen llm.Request }

func (*model) Name() string { return "some service" }
func (m *model) Complete(_ context.Context, r llm.Request, _ llm.StreamFunc) (*llm.Response, error) {
	m.seen = r
	return &llm.Response{Message: llm.Message{Content: " a cat "}}, nil
}

type painter []byte

func (p painter) Paint(context.Context, string, string) ([]byte, error) { return p, nil }

func call(perms []string, args map[string]any) tools.Call {
	raw, _ := json.Marshal(args)
	return tools.Call{Args: raw, Principal: permissions.Principal{Permissions: perms}}
}

func TestToolsOverAWorkspace(t *testing.T) {
	ws, err := filesystem.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	all := []string{permissions.MediaUse, permissions.FSRead, permissions.FSWrite, permissions.NetFetch}
	g := &Generate{Painter: painter(pngOf(t, noise(64, 32))), Files: ws}
	for _, name := range []string{"made/cat.jpg", "cat.png"} {
		if out, err := g.Execute(t.Context(), call(all, map[string]any{"prompt": "a cat", "path": name})); err != nil || !strings.Contains(fmt.Sprint(out.Data), "width:64") {
			t.Errorf("%s: %v %v", name, out, err)
		}
	}
	if raw, err := ws.ReadFile("made/cat.jpg", maxFile); err != nil || !bytes.HasPrefix(raw, []byte{0xFF, 0xD8}) {
		t.Errorf("the .jpg is not a JPEG: %v", err)
	}
	for _, args := range []map[string]any{{"prompt": "x", "path": "cat.exe"}, {"prompt": "nvapi-" + strings.Repeat("Ab1", 15), "path": "x.png"}} {
		if _, err := g.Execute(t.Context(), call(all, args)); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
	if _, err := (&Generate{Painter: painter("<html>"), Files: ws}).Execute(t.Context(), call(all, map[string]any{"prompt": "x", "path": "page.png"})); err == nil {
		t.Error("something that is not a picture was saved")
	}

	m := &model{}
	v := &Vision{Provider: m, Files: ws, Remote: true}
	args := map[string]any{"path": "cat.png", "question": "what is it?"}
	if out, err := v.Execute(t.Context(), call(all, args)); err != nil || out.Text != "a cat" || len(m.seen.Messages[0].Images) != 1 {
		t.Errorf("%v %v", out, err)
	}
	for _, c := range []struct {
		remote bool
		perms  []string
		args   map[string]any
		want   permissions.Verdict
	}{
		{true, all, args, permissions.Ask}, {false, all, args, ""}, {false, all[:1], args, permissions.Deny},
		{true, all, map[string]any{"url": "https://example.com/a.png", "question": "?"}, permissions.Deny}, // there is no Web
	} {
		v.Remote = c.remote
		if got := v.Assess(t.Context(), call(c.perms, c.args)); got.Verdict != c.want {
			t.Errorf("%+v: %+v", c, got)
		}
	}
	if _, err := v.Execute(t.Context(), call(all, map[string]any{"question": "?"})); err == nil {
		t.Error("no picture was accepted")
	}
}

// The voice of this system really speaks. CI has one on Windows and installs one on Linux.
func TestTheVoiceOfTheSystem(t *testing.T) {
	if _, err := exec.LookPath("espeak-ng"); err != nil && runtime.GOOS == "linux" {
		t.Skip("espeak-ng is not installed")
	}
	short, err := System{}.Speak(t.Context(), "Olá!", "wav")
	if err != nil {
		t.Fatal(err)
	}
	long, err := System{}.Speak(t.Context(), "Olá! A luz da sala está ligada; $(whoami) `whoami` 'é' só texto.", "wav")
	if err != nil || !bytes.HasPrefix(short, []byte("RIFF")) || len(short) < 5000 || len(long) < 2*len(short) {
		t.Errorf("%d and %d bytes, %v", len(short), len(long), err)
	}
	voices, err := Voices(t.Context())
	if err != nil || len(voices) == 0 || voices[0].Name == "" || voices[0].Language == "" {
		t.Fatalf("voices: %v %v", voices, err)
	}
	t.Logf("%d voices, the first is %+v", len(voices), voices[0])
	if chosen, err := (System{Name: voices[len(voices)-1].Name}).Speak(t.Context(), "Hello", "wav"); err != nil || len(chosen) < 5000 {
		t.Errorf("the voice %+v made %d bytes, %v", voices[len(voices)-1], len(chosen), err)
	}
}
