package instance

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yousan/hataori/internal/chat/textcatalog"
)

// configLanguage retains an empty override while sharing catalog validation.
// RawMessage lets type errors identify the exact people entry without its value.
func configLanguage(raw json.RawMessage, key string) (string, error) {
	var language string
	if len(raw) != 0 {
		if err := json.Unmarshal(raw, &language); err != nil {
			return "", fmt.Errorf("config: key %q must be a string", key)
		}
	}
	language = strings.TrimSpace(language)
	if _, err := textcatalog.ResolveLanguage("", language); err != nil {
		return "", fmt.Errorf("config: key %q must be en or ja, or empty to inherit", key)
	}
	return language, nil
}
