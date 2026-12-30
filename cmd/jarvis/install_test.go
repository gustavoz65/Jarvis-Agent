package main

import "testing"

func TestSameVersion(t *testing.T) {
	const commit = "014360b0000000000000000000000000000000aa"
	for _, tc := range []struct {
		installed, newest string
		want              bool
	}{
		{"v0.1.0", "v0.1.0", true},
		{"v0.1.1", "v0.1.10", false},
		{"014360b", commit, true},
		{"b870671", commit, false},
		{"014360b", "v0.1.0", false}, // the first release replaces what was compiled before it
		{"dev", commit, false},
		{"v0.1.0", "", false}, // it could not be found out
	} {
		if got := sameVersion(tc.installed, tc.newest); got != tc.want {
			t.Errorf("%s and %s: %v", tc.installed, tc.newest, got)
		}
	}
}
