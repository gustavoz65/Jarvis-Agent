// Package media looks at pictures, and makes pictures and speech.
package media

import (
	"context"
	"path"
	"slices"
	"strings"

	"github.com/gustavoz65/jarvis-agent/internal/security"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
	"github.com/gustavoz65/jarvis-agent/internal/tools/filesystem"
)

// Files is where pictures come from and where results go.
type Files interface {
	ReadFile(name string, limit int64) ([]byte, error)
	WriteFile(name string, content []byte) error
}

// Web downloads public files.
type Web interface {
	Download(ctx context.Context, address string, limit int64) (name string, content []byte, err error)
}

const maxFile = 25 << 20

// extension returns the one of a path, when it is among the allowed.
func extension(name string, allowed []string) (string, error) {
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")
	if !slices.Contains(allowed, ext) {
		return "", tools.Failf(tools.KindInvalidArguments, "the path must end in .%s", strings.Join(allowed, ", ."))
	}
	return ext, nil
}

// leaking refuses to send a credential to the service that makes the picture or the speech.
func leaking(text string) error {
	if security.HasSecret(text) {
		return tools.Failf(tools.KindDenied, "the text seems to carry a credential")
	}
	return nil
}

func written(c tools.Call) tools.Scope {
	var a struct{ Path string }
	_ = c.Bind(&a) // validated before
	return tools.Scope{Writes: []string{filesystem.Scope(a.Path)}}
}
