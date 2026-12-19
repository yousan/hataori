package instance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yousan/hataori/internal/agentupdate"
)

// agentUpdateConfig extracts common settings before an adapter's strict factory
// sees its section. It does not inspect commands or discover installations.
func agentUpdateConfig(data json.RawMessage, adapters map[string][]byte) (agentupdate.Policy, map[string]agentupdate.AdapterPolicy, error) {
	p := agentupdate.DefaultPolicy()
	if len(data) != 0 {
		var obj map[string]json.RawMessage
		if json.Unmarshal(data, &obj) != nil || obj == nil {
			return p, nil, fmt.Errorf("config: key %q: expected an object", "agent_updates")
		}
		// Map decoding keeps only the last of duplicate keys, including
		// escaped spellings of the same name. Refuse them before reading it.
		keys, err := objectKeys(data)
		if err != nil {
			return p, nil, fmt.Errorf("config: key %q: expected an object", "agent_updates")
		}
		for i, key := range keys {
			known := ""
			for _, setting := range []string{"enabled", "check_interval"} {
				if strings.EqualFold(key, setting) {
					known = setting
				}
			}
			switch {
			case known == "":
				return p, nil, fmt.Errorf("config: key %q: unknown setting", "agent_updates."+key)
			case key != known:
				return p, nil, fmt.Errorf("config: key %q: use the lowercase setting name", "agent_updates."+known)
			case slices.Contains(keys[:i], key):
				return p, nil, fmt.Errorf("config: key %q: duplicate setting names", "agent_updates."+known)
			}
		}
		if value, ok := obj["enabled"]; ok {
			if err := updateBool(value, &p.Enabled, "agent_updates.enabled"); err != nil {
				return p, nil, err
			}
		}
		if value, ok := obj["check_interval"]; ok {
			var interval string
			if json.Unmarshal(value, &interval) != nil {
				return p, nil, fmt.Errorf("config: key %q: expected a duration string", "agent_updates.check_interval")
			}
			d, err := time.ParseDuration(strings.TrimSpace(interval))
			if err != nil || d < agentupdate.MinCheckInterval || d > agentupdate.MaxCheckInterval {
				return p, nil, fmt.Errorf("config: key %q: duration must be between 1h and 168h", "agent_updates.check_interval")
			}
			p.CheckInterval = d
		}
	}
	policies := make(map[string]agentupdate.AdapterPolicy, len(adapters))
	for name, section := range adapters {
		a := agentupdate.DefaultAdapterPolicy()
		// Adapter sections are opaque to the general null check. Existing
		// factories accept a null section as defaults; keep it external.
		if bytes.Equal(bytes.TrimSpace(section), []byte("null")) {
			policies[name] = a
			continue
		}
		var obj map[string]json.RawMessage
		if json.Unmarshal(section, &obj) != nil || obj == nil {
			return p, nil, fmt.Errorf("config: key %q: expected an object", "adapters."+name)
		}
		// Inspect the original keys before map decoding collapses duplicates,
		// including escaped spellings, of the settings extracted here.
		keys, err := objectKeys(section)
		if err != nil {
			return p, nil, fmt.Errorf("config: key %q: expected an object", "adapters."+name)
		}
		hasCommand := false
		for i, key := range keys {
			// Factories decode struct fields case-insensitively. Do not let
			// a command alias bypass the managed-installation conflict.
			hasCommand = hasCommand || strings.EqualFold(key, "command")
			for _, common := range []string{"installation", "auto_update"} {
				if key != common && strings.EqualFold(key, common) {
					return p, nil, fmt.Errorf("config: key %q: use the lowercase setting name", "adapters."+name+"."+common)
				}
				if key == common && slices.Contains(keys[:i], key) {
					return p, nil, fmt.Errorf("config: key %q: duplicate setting names", "adapters."+name+"."+common)
				}
			}
		}
		changed := false
		if value, ok := obj["installation"]; ok {
			var mode string
			if json.Unmarshal(value, &mode) != nil {
				return p, nil, fmt.Errorf("config: key %q: expected external or managed", "adapters."+name+".installation")
			}
			a.Installation = agentupdate.Installation(strings.TrimSpace(mode))
			if a.Installation != agentupdate.External && a.Installation != agentupdate.Managed {
				return p, nil, fmt.Errorf("config: key %q: expected external or managed", "adapters."+name+".installation")
			}
			delete(obj, "installation")
			changed = true
		}
		if value, ok := obj["auto_update"]; ok {
			if err := updateBool(value, &a.AutoUpdate, "adapters."+name+".auto_update"); err != nil {
				return p, nil, err
			}
			delete(obj, "auto_update")
			changed = true
		}
		if hasCommand && a.Installation == agentupdate.Managed {
			return p, nil, fmt.Errorf("config: key %q: managed installation cannot be combined with command", "adapters."+name+".installation")
		}
		policies[name] = a
		if changed {
			// Map decoding collapses exact duplicates, and encoding sorts
			// aliases. Refuse either before it can change a factory's
			// sequential decoding (notably a string then null).
			var kept []string
			for _, key := range keys {
				if key == "installation" || key == "auto_update" {
					continue
				}
				for _, prior := range kept {
					if key == prior {
						return p, nil, fmt.Errorf("config: key %q: duplicate setting names", "adapters."+name)
					}
					if strings.EqualFold(key, prior) {
						return p, nil, fmt.Errorf("config: key %q: ambiguous case-variant setting names", "adapters."+name)
					}
				}
				kept = append(kept, key)
			}
			adapters[name], _ = json.Marshal(obj)
		}
	}
	return p, policies, nil
}

// objectKeys returns the decoded member names of a JSON object, in order and
// with duplicates kept. Escaped spellings decode to the same name.
func objectKeys(data []byte) ([]string, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return nil, fmt.Errorf("expected an object")
	}
	var keys []string
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		var value json.RawMessage
		if !ok || dec.Decode(&value) != nil {
			return nil, fmt.Errorf("invalid object member")
		}
		keys = append(keys, key)
	}
	return keys, nil
}

func updateBool(value json.RawMessage, dest *bool, key string) error {
	if string(value) == "null" || json.Unmarshal(value, dest) != nil {
		return fmt.Errorf("config: key %q: expected a boolean", key)
	}
	return nil
}
