package instance

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
)

var (
	ErrLocalSetupInvalid  = errors.New("dashboard setup: invalid configuration or loopback intent")
	ErrLocalSetupConflict = errors.New("dashboard setup: configuration or plan changed; inspect a new plan")
)

// LocalDashboardPlan describes configuration only, never listener readiness.
// Versions are non-bearer content fingerprints. No original configuration,
// credential or sign-in link belongs in a durable pending record.
// These pure helpers do not authorize callers or write files: the common
// setup operation must revalidate the current owner before rendering a write.
type LocalDashboardPlan struct {
	BaseVersion string `json:"base_version"`
	Version     string `json:"version"`
	Listen      string `json:"listen"`
	Change      bool   `json:"change"`
}

// PlanLocalDashboard adds only an explicit loopback listener. Existing local
// addresses are preserved. Legacy web configurations need an operator's
// explicit migration rather than an automatic proxy/TLS rewrite.
func PlanLocalDashboard(data []byte, listen string) (LocalDashboardPlan, error) {
	if !setupLoopback(listen) {
		return LocalDashboardPlan{}, ErrLocalSetupInvalid
	}
	fields, _, err := setupObject(data)
	if err != nil {
		return LocalDashboardPlan{}, ErrLocalSetupInvalid
	}
	cfg, err := ParseConfig(data)
	if err != nil {
		return LocalDashboardPlan{}, ErrLocalSetupInvalid
	}
	change := true
	if cfg.Dashboard != nil {
		if _, _, err := setupObject(fields["dashboard"].raw); err != nil {
			return LocalDashboardPlan{}, ErrLocalSetupInvalid
		}
		if cfg.Dashboard.Local != nil {
			current := cfg.Dashboard.Local.Listen
			if current == "" {
				current = "127.0.0.1:7466" // the existing dashboard default
			}
			if !setupLoopback(current) || current != listen {
				return LocalDashboardPlan{}, ErrLocalSetupConflict
			}
			change = false
		} else if cfg.Dashboard.OldForm {
			return LocalDashboardPlan{}, ErrLocalSetupConflict
		}
	}
	base := setupSum(data)
	return LocalDashboardPlan{BaseVersion: base, Version: setupSum([]byte("local-dashboard-v1\x00" + base + "\x00" + listen)), Listen: listen, Change: change}, nil
}

// RenderLocalDashboard returns new bytes only for the exact current plan.
// It preserves every byte outside the added/replaced dashboard value. The
// caller must serialize the compare/write and refuse external write races.
func RenderLocalDashboard(data []byte, plan LocalDashboardPlan) ([]byte, error) {
	current, err := PlanLocalDashboard(data, plan.Listen)
	if err != nil {
		return nil, err
	}
	if current != plan {
		return nil, ErrLocalSetupConflict
	}
	if !plan.Change {
		return bytes.Clone(data), nil
	}
	fields, end, _ := setupObject(data) // validated above
	value, _ := json.Marshal(plan.Listen)
	field, exists := fields["dashboard"]
	if !exists {
		return setupAppend(data, end, len(fields), "dashboard", append(append([]byte(`{"listen":`), value...), '}')), nil
	}
	dashboard, closeAt, _ := setupObject(field.raw)
	var replacement []byte
	if existing, ok := dashboard["listen"]; ok {
		// A web-only section can explicitly contain an empty listen value.
		// Replace that value, preserving every other byte and key once.
		replacement = append(bytes.Clone(field.raw[:existing.start]), value...)
		replacement = append(replacement, field.raw[existing.end:]...)
	} else {
		replacement = setupAppend(field.raw, closeAt, len(dashboard), "listen", value)
	}
	out := append(bytes.Clone(data[:field.start]), replacement...)
	return append(out, data[field.end:]...), nil
}

func setupLoopback(listen string) bool {
	if strings.TrimSpace(listen) != listen {
		return false
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil || port == "" {
		return false
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}

func setupSum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type setupField struct {
	raw        json.RawMessage
	start, end int
}

// setupObject records value spans and refuses ambiguous duplicate keys in
// either object being patched. Opaque, unrelated values are never rewritten.
func setupObject(data []byte) (map[string]setupField, int, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return nil, 0, ErrLocalSetupInvalid
	}
	fields := map[string]setupField{}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return nil, 0, ErrLocalSetupInvalid
		}
		if _, exists := fields[key]; exists {
			return nil, 0, ErrLocalSetupInvalid
		}
		var raw json.RawMessage
		if err := d.Decode(&raw); err != nil {
			return nil, 0, ErrLocalSetupInvalid
		}
		end := int(d.InputOffset())
		fields[key] = setupField{raw: raw, start: end - len(raw), end: end}
	}
	if token, err := d.Token(); err != nil || token != json.Delim('}') {
		return nil, 0, ErrLocalSetupInvalid
	}
	end := int(d.InputOffset()) - 1
	if _, err := d.Token(); err != io.EOF {
		return nil, 0, ErrLocalSetupInvalid
	}
	return fields, end, nil
}

func setupAppend(data []byte, end, fields int, key string, value []byte) []byte {
	out := bytes.Clone(data[:end])
	if fields != 0 {
		out = append(out, ',')
	}
	k, _ := json.Marshal(key)
	out = append(out, k...)
	out = append(out, ':')
	out = append(out, value...)
	return append(out, data[end:]...)
}
