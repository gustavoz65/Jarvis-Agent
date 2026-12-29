// Package permissions decides whether a requested action may run. The model asks; this package, and
// the user behind an approval, answer.
package permissions

import "slices"

// Tool permissions a user can hold. A tool lists the ones it needs.
const (
	FSRead        = "fs:read"
	FSWrite       = "fs:write"
	TerminalExec  = "terminal:exec"
	CodeRun       = "code:run"
	ScreenControl = "screen:control"
	MediaUse      = "media:use" // look at pictures, make pictures and speech
	NetFetch      = "net:fetch"
	BrowserUse    = "browser:use"
	MemoryRead    = "memory:read"
	MemoryWrite   = "memory:write"
	SkillsRead    = "skills:read"
	SkillsPropose = "skills:propose"
	AgentDelegate = "agent:delegate"
	ScheduleWrite = "schedule:write"
	BoardRead     = "board:read"
	BoardWrite    = "board:write"
	ConnectionUse = "connection:use"
	DeviceRead    = "device:read"
	DeviceControl = "device:control"
)

// All lists every known permission.
func All() []string {
	return []string{FSRead, FSWrite, TerminalExec, CodeRun, NetFetch, BrowserUse, ScreenControl, MediaUse, MemoryRead, MemoryWrite,
		SkillsRead, SkillsPropose, AgentDelegate, ScheduleWrite, BoardRead, BoardWrite, ConnectionUse, DeviceRead, DeviceControl}
}

// Defaults is what a new user gets: everything but arbitrary commands, the browser and the screen.
func Defaults() []string {
	return slices.DeleteFunc(All(), func(p string) bool { return p == TerminalExec || p == CodeRun || p == BrowserUse || p == ScreenControl })
}

// Known reports whether p exists.
func Known(p string) bool { return slices.Contains(All(), p) }

// Intersect keeps the permissions present in both lists. Delegation uses it, so a child never holds
// more than its parent.
func Intersect(a, b []string) []string {
	out := []string{}
	for _, p := range a {
		if slices.Contains(b, p) && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}
