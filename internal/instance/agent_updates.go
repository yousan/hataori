package instance

import (
	"bytes"
	"encoding/json"
	"fmt"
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
		for key := range obj {
			if key != "enabled" && key != "check_interval" {
				return p, nil, fmt.Errorf("config: key %q: unknown setting", "agent_updates."+key)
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
		hasCommand := false
		for key := range obj {
			// Factories decode struct fields case-insensitively. Do not let
			// a command alias bypass the managed-installation conflict.
			hasCommand = hasCommand || strings.EqualFold(key, "command")
			for _, common := range []string{"installation", "auto_update"} {
				if key != common && strings.EqualFold(key, common) {
					return p, nil, fmt.Errorf("config: key %q: use the lowercase setting name", "adapters."+name+"."+common)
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
			// aliases. Inspect the original keys before either can change a
			// factory's sequential decoding (notably a string then null).
			dec := json.NewDecoder(bytes.NewReader(section))
			if _, err := dec.Token(); err != nil {
				return p, nil, fmt.Errorf("config: key %q: expected an object", "adapters."+name)
			}
			var keys []string
			for dec.More() {
				token, err := dec.Token()
				if err != nil {
					return p, nil, fmt.Errorf("config: key %q: invalid setting name", "adapters."+name)
				}
				key, ok := token.(string)
				var value json.RawMessage
				if !ok || dec.Decode(&value) != nil {
					return p, nil, fmt.Errorf("config: key %q: invalid setting", "adapters."+name)
				}
				if key == "installation" || key == "auto_update" {
					continue
				}
				for _, prior := range keys {
					if key == prior {
						return p, nil, fmt.Errorf("config: key %q: duplicate setting names", "adapters."+name)
					}
					if strings.EqualFold(key, prior) {
						return p, nil, fmt.Errorf("config: key %q: ambiguous case-variant setting names", "adapters."+name)
					}
				}
				keys = append(keys, key)
			}
			adapters[name], _ = json.Marshal(obj)
		}
	}
	return p, policies, nil
}

func updateBool(value json.RawMessage, dest *bool, key string) error {
	if string(value) == "null" || json.Unmarshal(value, dest) != nil {
		return fmt.Errorf("config: key %q: expected a boolean", key)
	}
	return nil
}
