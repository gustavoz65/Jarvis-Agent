//go:build !linux && !darwin

package terminal

import (
	"os"

	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

const background = false

var errUnsupported = tools.Failf(tools.KindUnavailable, "background processes need Linux or macOS")

// private has nothing to look at: Windows shows every directory as writable by all, whatever its access
// list says. What the profile of a user holds is of that user there.
func private(os.FileInfo) bool { return true }

func launch(*Run, string, string, string) (int, string, error) { return 0, "", errUnsupported }
func birth(int) string                                         { return "" }
func stopGroup(int, string) error                              { return errUnsupported }
func feed(string, string) error                                { return errUnsupported }
func closeInput(process, string) error                         { return errUnsupported }
