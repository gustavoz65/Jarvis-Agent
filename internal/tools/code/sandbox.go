package code

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"time"

	"github.com/google/uuid"
)

// Sandboxes that JARVIS_CODE_SANDBOX may name.
const (
	Docker     = "docker"
	Bubblewrap = "bwrap"
)

const memory = 512 << 20

// sandbox is an interpreter that has no network, no files of this machine and no credentials.
type sandbox struct {
	// start prepares the command. stop ends it for good, since killing the command may leave the
	// container behind.
	start  func(ctx context.Context) (cmd *exec.Cmd, stop func())
	limits map[string]int64 // resource limits set from the inside, before the script
}

func inDocker(image string) sandbox {
	return sandbox{limits: map[string]int64{"FSIZE": 64 << 20, "CORE": 0, "NOFILE": 256}, start: func(ctx context.Context) (*exec.Cmd, func()) {
		name := "jarvis-code-" + uuid.NewString()
		cmd := exec.CommandContext(ctx, "docker", "run", "--rm", "--interactive", "--name", name, "--pull", "never", "--log-driver", "none", //nolint:gosec // the image comes from the configuration
			"--network", "none", "--read-only", "--tmpfs", "/tmp:size=64m,mode=1777", "--workdir", "/tmp", "--user", "65534:65534",
			"--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--memory", fmt.Sprint(memory), "--memory-swap", fmt.Sprint(memory),
			"--cpus", "1", "--pids-limit", "64", "--env", "HOME=/tmp", "--entrypoint", "python3", image, "-I", "-X", "utf8", "-c", boot)
		return cmd, func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			_ = exec.CommandContext(ctx, "docker", "kill", name).Run() //nolint:gosec // our own name; it fails when the container already ended
		}
	}}
}

func inBubblewrap(string) sandbox {
	return sandbox{limits: map[string]int64{"AS": 2 * memory, "NPROC": 256, "FSIZE": 64 << 20, "CORE": 0, "NOFILE": 256}, start: func(ctx context.Context) (*exec.Cmd, func()) {
		args := slices.Concat([]string{"--unshare-all", "--die-with-parent", "--new-session", "--clearenv", "--setenv", "HOME", "/tmp", "--setenv", "PATH", "/usr/local/bin:/usr/bin"},
			[]string{"--ro-bind", "/usr", "/usr", "--symlink", "usr/bin", "/bin", "--symlink", "usr/lib", "/lib", "--symlink", "usr/lib64", "/lib64", "--ro-bind-try", "/etc/ld.so.cache", "/etc/ld.so.cache"},
			[]string{"--proc", "/proc", "--dev", "/dev", "--size", fmt.Sprint(64 << 20), "--tmpfs", "/tmp", "--chdir", "/tmp", "--remount-ro", "/", "--cap-drop", "ALL"},
			[]string{"python3", "-I", "-X", "utf8", "-c", boot})
		cmd := exec.CommandContext(ctx, "bwrap", args...) //nolint:gosec // the words above
		// The first process inside is bwrap itself, and the script can read its environment.
		cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
		return cmd, func() {} // it dies with its parent
	}}
}

var sandboxes = map[string]func(image string) sandbox{Docker: inDocker, Bubblewrap: inBubblewrap}
