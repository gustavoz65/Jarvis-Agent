//go:build !windows

package media

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// recorder is a program that writes what a microphone hears, in the format of SampleRate.
func recorder() ([]string, error) {
	programs := [][]string{
		{"parec", "--raw", "--format=s16le", "--rate=16000", "--channels=1", "--latency-msec=30"},
		{"arecord", "-q", "-t", "raw", "-f", "S16_LE", "-r", "16000", "-c", "1"},
	}
	if runtime.GOOS == "darwin" {
		programs = [][]string{
			{"rec", "-q", "-t", "raw", "-e", "signed-integer", "-b", "16", "-r", "16000", "-c", "1", "-"},
			{"ffmpeg", "-loglevel", "error", "-f", "avfoundation", "-i", ":default", "-f", "s16le", "-ar", "16000", "-ac", "1", "-"},
		}
	}
	names := make([]string, len(programs))
	for i, p := range programs {
		if _, err := exec.LookPath(p[0]); err == nil {
			return p, nil
		}
		names[i] = p[0]
	}
	return nil, fmt.Errorf("%w: no program that records is installed: %s", ErrNoMicrophone, strings.Join(names, " or "))
}

// FindMicrophone tells what is missing to hear, without hearing.
func FindMicrophone() error {
	_, err := recorder()
	return err
}

type recording struct {
	io.Reader
	cmd    *exec.Cmd
	stderr bytes.Buffer
	stop   context.CancelFunc
}

// OpenMicrophone starts hearing, until the reader is closed.
func OpenMicrophone(ctx context.Context) (io.ReadCloser, error) {
	args, err := recorder()
	if err != nil {
		return nil, err
	}
	ctx, stop := context.WithCancel(ctx)
	r := &recording{cmd: exec.CommandContext(ctx, args[0], args[1:]...), stop: stop} //nolint:gosec // the words of this file
	r.cmd.Stderr = &r.stderr
	r.cmd.WaitDelay = 200 * time.Millisecond // a program that it started may keep the output open
	if r.Reader, err = r.cmd.StdoutPipe(); err == nil {
		err = r.cmd.Start()
	}
	if err != nil {
		stop()
		return nil, err
	}
	return r, nil
}

// Read implements io.Reader. The program ends by itself only when it cannot record.
func (r *recording) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err != nil {
		_ = r.cmd.Wait() // what it wrote is complete now
		err = fmt.Errorf("%w: %s: %.300s", ErrNoMicrophone, r.cmd.Args[0], strings.TrimSpace(r.stderr.String()))
	}
	return n, err
}

// Close implements io.Closer.
func (r *recording) Close() error {
	r.stop()
	_ = r.cmd.Wait() // it was killed
	return nil
}
