package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/identity"
	"github.com/gustavoz65/jarvis-agent/internal/repository/postgres"
)

// The containers of an installation that keeps everything on this machine. Their ports answer only to
// this machine, and their data is in volumes with the same names.
const (
	databaseContainer = "jarvis-db"
	modelContainer    = "jarvis-ollama"
	searchContainer   = "jarvis-search"
	databaseImage     = "pgvector/pgvector:pg17"
	modelImage        = "ollama/ollama:0.40.26"
	searchImage       = "searxng/searxng:2026.12.29-66aa12c6f"

	// localWindow is the context the local model is started with. More needs more memory.
	localWindow = 32768
)

// dockerCommand keeps the advertisements of the Docker command line out of the setup.
func dockerCommand(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "docker", args...) //nolint:gosec // the words of this file, and a model name after --
	cmd.Env = append(os.Environ(), "DOCKER_CLI_HINTS=false")
	return cmd
}

// docker runs a Docker command and returns what it printed.
func docker(ctx context.Context, env []string, args ...string) (string, error) {
	cmd := dockerCommand(ctx, args...)
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.Output()
	var failed *exec.ExitError
	if errors.As(err, &failed) {
		err = errors.New(strings.TrimSpace(string(failed.Stderr)))
	}
	return strings.TrimSpace(string(out)), err
}

func dockerReady(ctx context.Context) error {
	if _, err := exec.LookPath("docker"); err != nil {
		return errors.New(tr("Docker is not installed; see docker.com/get-started", "o Docker não está instalado; veja docker.com/get-started"))
	}
	if _, err := docker(ctx, nil, "info", "--format", "{{.ServerVersion}}"); err != nil {
		return fmt.Errorf(tr("Docker is not running, or this user may not use it: %w", "o Docker não está rodando, ou este usuário não pode usá-lo: %w"), err)
	}
	return nil
}

// download fetches an image that this machine does not have. Docker draws the progress when there is
// somebody to see it.
func download(ctx context.Context, image string, show bool) error {
	if exists(ctx, "image", image) {
		return nil
	}
	if !show {
		_, err := docker(ctx, nil, "pull", "--quiet", image)
		return err
	}
	cmd := dockerCommand(ctx, "pull", image)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func exists(ctx context.Context, kind, name string) bool {
	_, err := docker(ctx, nil, kind, "inspect", name)
	return err == nil
}

// startContainers starts what `jarvis setup` created. A container that is running stays as it is, if it can
// be reached.
func startContainers(ctx context.Context, names []string) error {
	if err := dockerReady(ctx); err != nil {
		return err
	}
	for _, name := range names {
		if err := startContainer(ctx, name); err != nil {
			return err
		}
	}
	return nil
}

func startContainer(ctx context.Context, name string) error {
	if _, err := docker(ctx, nil, "start", name); err != nil {
		return err
	}
	if unreachable, err := portless(ctx, name); err != nil || !unreachable {
		return err
	}
	// Docker Desktop may bring a container back without its port, when it starts with Windows. For Docker
	// it is running, so only a restart helps.
	if _, err := docker(ctx, nil, "restart", name); err != nil {
		return err
	}
	unreachable, err := portless(ctx, name)
	if err == nil && unreachable {
		err = fmt.Errorf(tr("the container %s is running, but Docker did not open its port on this machine. Restart Docker and try again",
			"o contêiner %s está rodando, mas o Docker não abriu a porta dele nesta máquina. Reinicie o Docker e tente de novo"), name)
	}
	return err
}

// portless tells that a container should have a port on this machine and does not.
func portless(ctx context.Context, name string) (bool, error) {
	missing, err := docker(ctx, nil, "container", "inspect", "--format",
		"{{range $p, $_ := .HostConfig.PortBindings}}{{if not (index $.NetworkSettings.Ports $p)}}{{$p}} {{end}}{{end}}", name)
	return missing != "", err
}

// ensureDatabase starts PostgreSQL in Docker, creating it the first time, and returns its address.
func ensureDatabase(ctx context.Context) (string, error) {
	if !exists(ctx, "container", databaseContainer) {
		if exists(ctx, "volume", databaseContainer) {
			return "", fmt.Errorf(tr("the volume %s has the data of an earlier database, whose password was lost with its container. Rename or remove it if you do not need that data",
				"o volume %s tem os dados de um banco anterior, cuja senha se perdeu com o contêiner. Renomeie ou remova o volume se não precisar desses dados"), databaseContainer)
		}
		port, err := freePort(ctx, 5434)
		if err != nil {
			return "", err
		}
		password, _ := identity.NewSecret("")
		if _, err := docker(ctx, []string{"POSTGRES_PASSWORD=" + password}, "run", "--detach", "--name", databaseContainer, "--restart", "unless-stopped",
			"--env", "POSTGRES_USER=jarvis", "--env", "POSTGRES_DB=jarvis", "--env", "POSTGRES_PASSWORD",
			"--publish", fmt.Sprintf("127.0.0.1:%d:5432", port), "--volume", databaseContainer+":/var/lib/postgresql/data", databaseImage); err != nil {
			return "", err
		}
	} else if err := startContainer(ctx, databaseContainer); err != nil {
		return "", err
	}
	host, err := published(ctx, databaseContainer, "5432")
	if err != nil {
		return "", err
	}
	password := ""
	vars, err := docker(ctx, nil, "container", "inspect", "--format", "{{range .Config.Env}}{{println .}}{{end}}", databaseContainer)
	for v := range strings.Lines(vars) {
		if p, ok := strings.CutPrefix(strings.TrimSpace(v), "POSTGRES_PASSWORD="); ok {
			password = p
		}
	}
	if err != nil || password == "" {
		return "", fmt.Errorf("the container %s was not created by Jarvis", databaseContainer)
	}
	address := (&url.URL{Scheme: "postgres", User: url.UserPassword("jarvis", password), Host: host, Path: "/jarvis", RawQuery: "sslmode=disable"}).String()
	return address, waitDatabase(ctx, address)
}

func waitDatabase(ctx context.Context, address string) error {
	return eventually(ctx, time.Minute, func() error {
		pool, err := postgres.Open(ctx, address, 1)
		if err == nil {
			pool.Close()
		}
		return err
	})
}

// ensureOllama starts Ollama in Docker, with the graphics card when Docker can use one, and returns the
// address of its API.
func ensureOllama(ctx context.Context) (string, error) {
	if exists(ctx, "container", modelContainer) {
		if err := startContainer(ctx, modelContainer); err != nil {
			return "", err
		}
	} else {
		port, err := freePort(ctx, 11435)
		if err != nil {
			return "", err
		}
		args := []string{"run", "--detach", "--name", modelContainer, "--restart", "unless-stopped", "--env", "OLLAMA_CONTEXT_LENGTH=" + strconv.Itoa(localWindow),
			"--publish", fmt.Sprintf("127.0.0.1:%d:11434", port), "--volume", modelContainer + ":/root/.ollama"}
		if runtimes, err := docker(ctx, nil, "info", "--format", "{{json .Runtimes}}"); err == nil && strings.Contains(runtimes, "nvidia") {
			args = append(args, "--gpus", "all")
		}
		if _, err := docker(ctx, nil, append(args, modelImage)...); err != nil {
			return "", err
		}
	}
	host, err := published(ctx, modelContainer, "11434")
	if err != nil {
		return "", err
	}
	base := "http://" + host
	return base + "/v1", eventually(ctx, time.Minute, func() error { return ping(ctx, base+"/api/version") })
}

// searchSettings let programs ask SearXNG, which only this machine reaches.
const searchSettings = `use_default_settings: true
search:
  formats: [html, json]
server:
  secret_key: %q
  limiter: false
`

// ensureSearch starts SearXNG in Docker, creating it the first time, and returns its address.
func ensureSearch(ctx context.Context) (string, error) {
	if exists(ctx, "container", searchContainer) {
		if err := startContainer(ctx, searchContainer); err != nil {
			return "", err
		}
	} else {
		port, err := freePort(ctx, 8089)
		if err != nil {
			return "", err
		}
		secret, _ := identity.NewSecret("")
		// Its server listens on IPv6 by default, and does not start in a Docker without it.
		if _, err := docker(ctx, []string{"SETTINGS=" + fmt.Sprintf(searchSettings, secret)}, "run", "--detach", "--name", searchContainer, "--restart", "unless-stopped",
			"--env", "SETTINGS", "--env", "GRANIAN_HOST=0.0.0.0", "--publish", fmt.Sprintf("127.0.0.1:%d:8080", port), "--entrypoint", "sh", searchImage,
			"-c", `printf '%s' "$SETTINGS" > /etc/searxng/settings.yml && exec /usr/local/searxng/entrypoint.sh`); err != nil {
			return "", err
		}
	}
	host, err := published(ctx, searchContainer, "8080")
	if err != nil {
		return "", err
	}
	base := "http://" + host
	return base, eventually(ctx, time.Minute, func() error { return ping(ctx, base+"/healthz") })
}

// pullModel downloads a model into Ollama, unless it is there.
func pullModel(ctx context.Context, name string, show bool) error {
	if _, err := docker(ctx, nil, "exec", modelContainer, "ollama", "show", "--", name); err == nil {
		return nil
	}
	if !show {
		_, err := docker(ctx, nil, "exec", modelContainer, "ollama", "pull", "--", name)
		return err
	}
	cmd := dockerCommand(ctx, "exec", "--tty", modelContainer, "ollama", "pull", "--", name)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// published is the address on this machine of a port of a container.
func published(ctx context.Context, name, port string) (string, error) {
	out, err := docker(ctx, nil, "port", name, port)
	first, _, _ := strings.Cut(out, "\n")
	if err == nil && first == "" {
		err = fmt.Errorf("the container %s does not publish the port %s", name, port)
	}
	return strings.TrimSpace(first), err
}

func ping(ctx context.Context, address string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", address, resp.Status)
	}
	return nil
}

func eventually(ctx context.Context, limit time.Duration, try func() error) error {
	for deadline := time.Now().Add(limit); ; time.Sleep(500 * time.Millisecond) {
		err := try()
		if err == nil || ctx.Err() != nil || time.Now().After(deadline) {
			return errors.Join(err, ctx.Err())
		}
	}
}

func freePort(ctx context.Context, prefer int) (int, error) {
	var ln net.Listener
	var err error
	for _, port := range []int{prefer, 0} {
		if ln, err = (&net.ListenConfig{}).Listen(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
			defer ln.Close()
			return ln.Addr().(*net.TCPAddr).Port, nil
		}
	}
	return 0, err
}
