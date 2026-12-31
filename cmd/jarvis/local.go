package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/app"
	"github.com/gustavoz65/jarvis-agent/internal/config"
	"github.com/gustavoz65/jarvis-agent/internal/identity"
	"github.com/gustavoz65/jarvis-agent/internal/observability"
)

// maxLog is the size from which the log starts over.
const maxLog = 5 << 20

// localConfig reads the configuration of an agent that runs in this process.
func localConfig(env environment) (config.Config, error) {
	defaults := map[string]string{"JARVIS_DB_AUTO_MIGRATE": "true", "JARVIS_CONNECTIONS_LOCAL": "true", "JARVIS_HTTP_REQUESTS_PER_MINUTE": "6000", "JARVIS_HTTP_SHUTDOWN_TIMEOUT": "10s"}
	if dir, err := os.UserCacheDir(); err == nil {
		defaults["JARVIS_STATE_DIR"] = filepath.Join(dir, "jarvis")
	}
	defaults["JARVIS_BACKUP_DIR"] = env.settings.backups()
	return config.Load(func(name string) (string, bool) {
		if v, ok := env.lookup(name); ok && v != "" {
			return v, true
		}
		v, ok := defaults[name]
		return v, ok
	})
}

// splitContainers separates the containers without which there is no conversation from those of a tool,
// which nobody should wait for.
func splitContainers(names, provider string) (needed, others []string) {
	for name := range strings.FieldsFuncSeq(names, func(r rune) bool { return r == ',' }) {
		if name == databaseContainer || name == modelContainer && provider == "ollama" {
			needed = append(needed, name)
		} else {
			others = append(others, name)
		}
	}
	return needed, others
}

// startLocal runs the whole agent in this process, on a port that only this machine reaches, and
// returns a client for it. The token lives as long as the process.
func startLocal(ctx context.Context, env environment) (*remote, error) {
	cfg, err := localConfig(env)
	if err != nil {
		return nil, err
	}
	names, _ := env.lookup("JARVIS_CONTAINERS")
	needed, others := splitContainers(names, cfg.LLM.Primary.Provider)
	if len(needed) > 0 {
		if err := startContainers(ctx, needed, func() {
			if env.waits != nil {
				env.waits(tr("Opening Docker", "Abrindo o Docker"))
			}
		}); err != nil {
			return nil, err
		}
		if slices.Contains(needed, databaseContainer) {
			if err := waitDatabase(ctx, cfg.Database.URL.Reveal()); err != nil {
				return nil, fmt.Errorf(tr("the database did not answer for a minute; `docker logs %s` may say why: %w",
					"o banco de dados não respondeu em um minuto; `docker logs %s` pode dizer o motivo: %w"), databaseContainer, err)
			}
		}
	}
	if err := os.MkdirAll(cfg.Tools.StateDir, 0o700); err != nil {
		return nil, err
	}
	file := filepath.Join(cfg.Tools.StateDir, "jarvis.log")
	mode := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if info, err := os.Stat(file); err == nil && info.Size() > maxLog {
		mode |= os.O_TRUNC
	}
	log, err := os.OpenFile(file, mode, 0o600)
	if err != nil {
		return nil, err
	}
	logger := observability.NewLogger(log, cfg.LogLevel)
	if len(others) > 0 {
		go func() {
			if err := startContainers(ctx, others, func() {}); err != nil && ctx.Err() == nil {
				logger.Warn("some containers did not start; their tools will fail", "containers", others, "err", err)
			}
		}()
	}
	a, err := app.New(ctx, cfg, logger)
	if err != nil {
		return nil, errors.Join(err, log.Close())
	}
	fail := func(err error) (*remote, error) {
		a.Close()
		return nil, errors.Join(err, log.Close())
	}
	user, err := localUser(ctx, env, a)
	if err != nil {
		return fail(err)
	}
	token, secret, err := a.Identity.IssueToken(ctx, user.ID, "terminal", []identity.Scope{identity.ScopeAgent, identity.ScopeApprovals, identity.ScopeManage, identity.ScopeAdmin}, 7*24*time.Hour)
	if err != nil {
		return fail(err)
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return fail(err)
	}
	serving, stop := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan error, 1)
	go func() { done <- a.Serve(serving, ln, true) }()
	trouble := func() error { return nil }
	if a.Backups != nil {
		trouble = a.Backups.Problem
	}
	return &remote{base: "http://" + ln.Addr().String(), token: secret, http: &http.Client{}, facts: facts(cfg), log: logger, trouble: trouble, close: func() {
		end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = a.Store.RevokeToken(end, token.ID) // it expires anyway
		stop()
		<-done
		a.Close()
		_ = log.Close()
	}}, nil
}

func facts(cfg config.Config) [][2]string {
	files := cfg.Tools.Workspace
	if files == "" {
		files = tr("none", "nenhum")
	}
	return [][2]string{{tr("model", "modelo"), cfg.LLM.Primary.Model}, {tr("files", "arquivos"), files}}
}

// localUser is JARVIS_USER, or the only user there is.
func localUser(ctx context.Context, env environment, a *app.App) (identity.User, error) {
	if v, _ := env.lookup("JARVIS_USER"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			return identity.User{}, errors.New("JARVIS_USER is not a user ID")
		}
		return a.Store.User(ctx, id)
	}
	users, err := a.Store.Users(ctx)
	if err != nil {
		return identity.User{}, err
	}
	switch len(users) {
	case 0:
		return identity.User{}, errors.New("the database has no user yet; run `jarvis setup`")
	case 1:
		return users[0], nil
	}
	return identity.User{}, fmt.Errorf("the database has %d users; set JARVIS_USER to one of `jarvis user list`", len(users))
}

// serve runs the API and the worker in the foreground, for a machine that stays on.
func serve(ctx context.Context, env environment, args []string) error {
	f := newFlags(env, "serve")
	addr := f.String("addr", "", "where to listen (JARVIS_HTTP_ADDR, 127.0.0.1:8080 by default)")
	if err := f.Parse(args); err != nil {
		return err
	}
	cfg, err := localConfig(env)
	if err != nil {
		return err
	}
	if v, _ := env.lookup("JARVIS_HTTP_ADDR"); v == "" {
		cfg.HTTP.Addr = "127.0.0.1:8080"
	}
	if *addr != "" {
		cfg.HTTP.Addr = *addr
	}
	flush, err := observability.Setup(ctx, "jarvis", app.Version)
	if err != nil {
		return err
	}
	logger := observability.NewLogger(env.out, cfg.LogLevel)
	a, err := app.New(ctx, cfg, logger)
	if err != nil {
		return err
	}
	defer a.Close()
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.HTTP.Addr)
	if err != nil {
		return err
	}
	at := ln.Addr().(*net.TCPAddr)
	host := at.IP.String()
	if at.IP.IsUnspecified() {
		host = "127.0.0.1"
	}
	stop, err := startDevices(ctx, env, "http://"+net.JoinHostPort(host, strconv.Itoa(at.Port)), logger)
	if err != nil {
		return err
	}
	defer stop()
	err = a.Serve(ctx, ln, true)
	end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return errors.Join(err, flush(end))
}
