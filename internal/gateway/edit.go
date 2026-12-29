package gateway

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"gopkg.in/yaml.v3"
)

// AddDevice writes a device into the configuration file, keeping what the user wrote in it. The fields
// are those of the file. Nothing changes when the result would not load.
func AddDevice(path string, fields map[string]any) error {
	var item yaml.Node
	if err := item.Encode(fields); err != nil {
		return err
	}
	return edit(path, func(list *yaml.Node) error {
		list.Style = 0 // an empty list is written as [], and items do not fit there
		list.Content = append(list.Content, &item)
		return nil
	})
}

// RemoveDevice takes a device out of the configuration file, and the file away with the last one.
func RemoveDevice(path, name string) error {
	return edit(path, func(list *yaml.Node) error {
		n := len(list.Content)
		list.Content = slices.DeleteFunc(list.Content, func(item *yaml.Node) bool {
			var e struct{ Name string }
			return item.Decode(&e) == nil && e.Name == name
		})
		if len(list.Content) == n {
			return fmt.Errorf("there is no device %q in %s", name, path)
		}
		return nil
	})
}

func edit(path string, change func(list *yaml.Node) error) error {
	raw, err := os.ReadFile(path) //nolint:gosec // the user's own configuration
	if errors.Is(err, fs.ErrNotExist) {
		raw, err = []byte("# The devices that Jarvis controls from this machine. See docs/architecture/DEVICE_PROTOCOL.md.\ndevices: []\n"), nil
	}
	if err != nil {
		return err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	var list *yaml.Node
	if len(doc.Content) == 1 && doc.Content[0].Kind == yaml.MappingNode {
		for i, key := range doc.Content[0].Content {
			if i%2 == 0 && key.Value == "devices" {
				list = doc.Content[0].Content[i+1]
			}
		}
	}
	if list == nil || list.Kind != yaml.SequenceNode {
		return fmt.Errorf("%s has no list of devices", path)
	}
	if err := change(list); err != nil {
		return err
	}
	if len(list.Content) == 0 {
		return os.Remove(path)
	}
	if raw, err = yaml.Marshal(&doc); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	draft := path + ".tmp"
	if err := os.WriteFile(draft, raw, 0o600); err != nil {
		return err
	}
	if _, err := LoadDrivers(draft); err != nil {
		return errors.Join(err, os.Remove(draft))
	}
	return os.Rename(draft, path)
}
