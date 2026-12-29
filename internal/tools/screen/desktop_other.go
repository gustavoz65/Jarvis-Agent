//go:build !windows

package screen

import "errors"

// NewDesktop returns the screen of this machine.
func NewDesktop() (Desktop, error) {
	return nil, errors.New("using the screen only works on Windows for now")
}
