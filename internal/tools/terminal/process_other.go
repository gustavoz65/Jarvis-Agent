//go:build !linux && !darwin

package terminal

import (
	"os"

	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

const background = false

var errUnsupported = tools.Failf(tools.KindUnavailable, "background processes need Linux or macOS")

func launch(*Run, string, string, string) (int, string, error) { return 0, "", errUnsupported }
func ours(os.FileInfo) bool                                    { return true }
func birth(int) string                                         { return "" }
func stopGroup(int, string) error                              { return errUnsupported }
func feed(string, string) error                                { return errUnsupported }
func closeInput(process, string) error                         { return errUnsupported }
