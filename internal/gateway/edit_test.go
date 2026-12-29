package gateway

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheListKeepsWhatTheUserWrote(t *testing.T) {
	path := filepath.Join(t.TempDir(), "home", "devices.yaml")
	add := func(name, url string) error {
		return AddDevice(path, map[string]any{"name": name, "driver": "http", "url": url})
	}
	if err := add("lamp", "http://192.168.0.50/"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if err := os.WriteFile(path, []byte(strings.Replace(string(raw), "devices:", "devices: # mine", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := add("fan: 2", "http://192.168.0.51/"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][2]string{{"lamp", "http://192.168.0.52/"}, {"x", "http://example.com/"}, {"", "http://192.168.0.52/"}} {
		if add(bad[0], bad[1]) == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
	drivers, err := LoadDrivers(path)
	raw, _ = os.ReadFile(path)
	if err != nil || len(drivers) != 2 || drivers[1].Device().Name != "fan: 2" || !strings.Contains(string(raw), "# mine") {
		t.Errorf("%v %d\n%s", err, len(drivers), raw)
	}
	if RemoveDevice(path, "none") == nil {
		t.Error("a device that does not exist was removed")
	}
	if err := RemoveDevice(path, "lamp"); err != nil {
		t.Error(err)
	}
	if err := RemoveDevice(path, "fan: 2"); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("an empty list was left, which does not load")
	}
}
