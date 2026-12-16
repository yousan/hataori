// Package golden reads frozen protocol messages from per-version JSON Lines archives.
// It is used only by tests; data includes the original message's trailing newline.
package golden

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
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
