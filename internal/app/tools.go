package app

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/board"
	"github.com/gustavoz65/jarvis-agent/internal/identity"
	"github.com/gustavoz65/jarvis-agent/internal/memory"
	"github.com/gustavoz65/jarvis-agent/internal/scheduler"
	"github.com/gustavoz65/jarvis-agent/internal/security"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
	"github.com/gustavoz65/jarvis-agent/internal/tools/browser"
	"github.com/gustavoz65/jarvis-agent/internal/tools/code"
	"github.com/gustavoz65/jarvis-agent/internal/tools/filesystem"
	"github.com/gustavoz65/jarvis-agent/internal/tools/media"
	"github.com/gustavoz65/jarvis-agent/internal/tools/screen"
	"github.com/gustavoz65/jarvis-agent/internal/tools/session"
	"github.com/gustavoz65/jarvis-agent/internal/tools/terminal"
	"github.com/gustavoz65/jarvis-agent/internal/tools/web"
	"github.com/gustavoz65/jarvis-agent/internal/weather"
)

// registerTools fills the registry with what this process is configured to offer.
func (a *App) registerTools(r *tools.Registry, extra ...tools.Tool) error {
	list := session.Tools(a.Store, memory.Terms)
	list = append(list, a.Memory.Tools()...)
	list = append(list, a.Skills.Tools()...)
	list = append(list, a.Devices.Tools()...)
	list = append(list, a.Connections.Tools()...)
	list = append(list, &scheduler.Tool{Service: a.Schedules})
	list = append(list, &weather.Tool{Service: a.Weather, Home: func(ctx context.Context, id uuid.UUID) (string, error) {
		u, err := a.Store.User(ctx, id)
		return u.Preferences[identity.Place], err
	}})
	list = append(list, extra...)
	fetch := web.NewFetch(security.PublicTransport(10 * time.Second))
	list = append(list, fetch)
	if s := a.Config.Tools.Search; s.Provider != "" {
		search, err := web.NewSearch(s.Provider, s.URL, s.Key.Reveal())
		if err != nil {
			return fmt.Errorf("JARVIS_SEARCH_PROVIDER: %w", err)
		}
		list = append(list, search)
	}
	vision, err := a.newVision(fetch)
	if err != nil {
		return fmt.Errorf("JARVIS_VISION_MODELS: %w", err)
	}
	if vision != nil {
		list = append(list, vision)
	}
	outside := board.Outside{Sessions: a.Store, Web: fetch}
	if a.Config.Tools.BrowserEnabled {
		var logins browser.Logins
		if a.Vault.Box != nil {
			logins = a.Vault
		}
		b := browser.New(a.Config.Tools.ChromePath, security.PublicDialer(10*time.Second).DialContext, logins, a.Log)
		if vision != nil {
			b.Eyes = vision
		}
		a.onClose(b.Close)
		list = append(list, b.Tools()...)
	}
	if a.Config.Tools.ScreenEnabled {
		desktop, err := screen.NewDesktop()
		if err != nil {
			return fmt.Errorf("JARVIS_SCREEN_ENABLED: %w", err)
		}
		s := &screen.Screen{Desktop: desktop}
		if vision != nil {
			s.Eyes = vision
		}
		list = append(list, s.Tools()...)
	}
	if dir := a.Config.Tools.Workspace; dir != "" {
		ws, err := filesystem.Open(dir)
		if err != nil {
			return fmt.Errorf("JARVIS_WORKSPACE: %w", err)
		}
		a.onClose(func() { _ = ws.Close() })
		list = append(list, ws.Tools()...)
		outside.Files = ws
		if vision != nil {
			vision.Files = ws
		}
		painter, err := newPainter(a.Config, fetch)
		if err != nil {
			return err
		}
		if painter != nil {
			list = append(list, &media.Generate{Painter: painter, Files: ws})
		}
		voice, err := NewVoice(a.Config)
		if err != nil {
			return err
		}
		if voice != nil {
			list = append(list, &media.Synthesize{Voice: voice, Files: ws})
		}
		if a.Config.Tools.TerminalEnabled {
			processes, err := terminal.NewProcesses(filepath.Join(a.Config.Tools.StateDir, "processes"))
			if err != nil {
				return err
			}
			t, err := terminal.New(dir, a.Config.Tools.TerminalLogins, processes)
			if err != nil {
				return err
			}
			a.inBackground(time.Minute, "stop forgotten processes", processes.Sweep)
			list = append(list, t.Tools()...)
		}
	}
	if name := a.Config.Tools.CodeSandbox; name != "" {
		run, err := code.New(name, a.Config.Tools.CodeImage)
		if err != nil {
			return fmt.Errorf("JARVIS_CODE_SANDBOX: %w", err)
		}
		list = append(list, run)
	}
	list = append(list, a.Board.Tools(outside)...)
	return r.Register(list...)
}
