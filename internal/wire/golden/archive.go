// Package golden stores frozen protocol messages in one JSON Lines archive per version.
// It is used only by tests; data includes the original message's trailing newline.
package golden

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
)

type entry struct {
	Name string `json:"name"`
	Data string `json:"data"`
}

// Read returns the original names and bytes of every message in an archive.
func Read(path string) (map[string][]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	d := json.NewDecoder(f)
	messages := make(map[string][]byte)
	for {
		var e entry
		if err := d.Decode(&e); err == io.EOF {
			return messages, nil
		} else if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if e.Name == "" || !json.Valid([]byte(e.Data)) {
			return nil, fmt.Errorf("%s: invalid message %q", path, e.Name)
		}
		if _, exists := messages[e.Name]; exists {
			return nil, fmt.Errorf("%s: duplicate message %q", path, e.Name)
		}
		messages[e.Name] = []byte(e.Data)
	}
}

// Write creates a new archive in name order and refuses to overwrite a version.
func Write(path string, messages map[string][]byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	names := make([]string, 0, len(messages))
	for name := range messages {
		names = append(names, name)
	}
	sort.Strings(names)
	e := json.NewEncoder(f)
	e.SetEscapeHTML(false)
	for _, name := range names {
		if err := e.Encode(entry{Name: name, Data: string(messages[name])}); err != nil {
			return err
		}
	}
	return f.Close()
}
