package adminmetrics

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const maxPrometheusSettings = 65536
const maxPrometheusSecret = 4096

var errPrometheusSettings = errors.New("invalid Prometheus settings")
var errPrometheusCredentials = errors.New("Prometheus credentials unavailable")

// PrometheusSettings is an inert connection-settings fragment, separate from
// builtin settings and query planning. Only file references may hold auth inputs.
// Files are relative to the trusted config directory, following the existing
// token_file convention. This helper neither opens that directory nor installs
// a provider; the integrating owner must supply its confined secret reader.
type PrometheusSettings struct {
	BaseURL           string `json:"base_url"`
	TimeoutSeconds    int64  `json:"request_timeout_seconds"`
	BearerTokenFile   string `json:"bearer_token_file,omitempty"`
	BasicUsernameFile string `json:"basic_username_file,omitempty"`
	BasicPasswordFile string `json:"basic_password_file,omitempty"`
}

// ReadPrometheusSettings accepts one bounded JSON object, with exact field names,
// no duplicates, no nulls and no unknown fields. Failures return no input values.
// It never resolves a reference. Timeout must be 1..300 whole seconds.
func ReadPrometheusSettings(r io.Reader) (PrometheusSettings, error) {
	var s PrometheusSettings
	b, err := io.ReadAll(io.LimitReader(r, maxPrometheusSettings+1))
	if err != nil || len(b) > maxPrometheusSettings {
		return PrometheusSettings{}, errPrometheusSettings
	}
	d := json.NewDecoder(strings.NewReader(string(b)))
	tok, err := d.Token()
	if err != nil || tok != json.Delim('{') {
		return PrometheusSettings{}, errPrometheusSettings
	}
	seen := make(map[string]bool)
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		if err != nil || !ok || seen[key] {
			return PrometheusSettings{}, errPrometheusSettings
		}
		seen[key] = true
		var raw json.RawMessage
		if d.Decode(&raw) != nil || string(raw) == "null" {
			return PrometheusSettings{}, errPrometheusSettings
		}
		var target any
		switch key {
		case "base_url":
			target = &s.BaseURL
		case "request_timeout_seconds":
			target = &s.TimeoutSeconds
		case "bearer_token_file":
			target = &s.BearerTokenFile
		case "basic_username_file":
			target = &s.BasicUsernameFile
		case "basic_password_file":
			target = &s.BasicPasswordFile
		default:
			return PrometheusSettings{}, errPrometheusSettings
		}
		if json.Unmarshal(raw, target) != nil {
			return PrometheusSettings{}, errPrometheusSettings
		}
	}
	if tok, err = d.Token(); err != nil || tok != json.Delim('}') {
		return PrometheusSettings{}, errPrometheusSettings
	}
	if _, err = d.Token(); err != io.EOF || s.Validate() != nil {
		return PrometheusSettings{}, errPrometheusSettings
	}
	return s, nil
}

// Validate checks values without network, filesystem, environment or secret
// access. URL userinfo, query and fragment are forbidden, including empty ones.
func (s PrometheusSettings) Validate() error {
	if len(s.BaseURL) == 0 || len(s.BaseURL) > 4096 || strings.ContainsAny(s.BaseURL, "?#\\") || strings.IndexFunc(s.BaseURL, unicode.IsSpace) >= 0 {
		return errPrometheusSettings
	}
	u, err := url.Parse(s.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Opaque != "" || !prometheusHostname(u.Hostname()) {
		return errPrometheusSettings
	}
	if strings.ContainsAny(u.Path, "\\") || strings.IndexFunc(u.Path, unicode.IsControl) >= 0 {
		return errPrometheusSettings
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return errPrometheusSettings
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return errPrometheusSettings
	}
	if s.TimeoutSeconds < 1 || s.TimeoutSeconds > 300 {
		return errPrometheusSettings
	}
	for _, ref := range []string{s.BearerTokenFile, s.BasicUsernameFile, s.BasicPasswordFile} {
		if ref != "" && !prometheusSecretReference(ref) {
			return errPrometheusSettings
		}
	}
	if (s.BasicUsernameFile == "") != (s.BasicPasswordFile == "") || (s.BearerTokenFile != "" && s.BasicUsernameFile != "") {
		return errPrometheusSettings
	}
	return nil
}

func prometheusHostname(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == ""
	}
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

func prometheusSecretReference(ref string) bool {
	return len(ref) <= 255 && ref != "." && fs.ValidPath(ref) && !strings.ContainsAny(ref, "\\:") && strings.IndexFunc(ref, func(c rune) bool { return unicode.IsSpace(c) || unicode.IsControl(c) }) < 0
}

// Timeout returns the validated timeout. An invalid snapshot has no timeout.
func (s PrometheusSettings) Timeout() time.Duration {
	if s.Validate() != nil {
		return 0
	}
	return time.Duration(s.TimeoutSeconds) * time.Second
}

// PrometheusCredentials never serializes or formats its values. Accessors expose
// secrets only to the eventual in-memory consumer; it must not persist or log
// those returned strings. No transport or consumer is installed by this helper.
type PrometheusCredentials struct {
	// A closure hides captured strings even when fmt cannot call Format on an
	// enclosing unexported field, including unsupported formatting verbs.
	values func() (bearer, username, password string)
}

type prometheusSecretValues struct {
	bearer, username, password string
}

func (c PrometheusCredentials) BearerToken() string {
	if c.values == nil {
		return ""
	}
	bearer, _, _ := c.values()
	return bearer
}
func (c PrometheusCredentials) BasicAuth() (string, string) {
	if c.values == nil {
		return "", ""
	}
	_, username, password := c.values()
	return username, password
}
func (PrometheusCredentials) Format(f fmt.State, _ rune)   { io.WriteString(f, "[redacted]") }
func (PrometheusCredentials) MarshalJSON() ([]byte, error) { return []byte(`"[redacted]"`), nil }
func (PrometheusCredentials) MarshalText() ([]byte, error) { return []byte("[redacted]"), nil }

// ResolvePrometheusCredentials reads only the chosen references on each call;
// there is no cache and settings remain unchanged. read must be a trusted reader
// confined to the config directory (including symlink confinement), bounded to
// regular secret files. Tests supply only fakes. Reader errors are never wrapped
// or logged, because they may contain paths or credential values. Like existing
// token files, surrounding whitespace is removed. Basic usernames cannot contain
// a colon; empty, oversized or control-bearing values are refused atomically.
func ResolvePrometheusCredentials(s PrometheusSettings, read func(string) ([]byte, error)) (PrometheusCredentials, error) {
	if s.Validate() != nil {
		return PrometheusCredentials{}, errPrometheusSettings
	}
	if s.BearerTokenFile == "" && s.BasicUsernameFile == "" {
		return PrometheusCredentials{}, nil
	}
	values := &prometheusSecretValues{}
	for _, field := range []struct {
		ref string
		dst *string
	}{{s.BearerTokenFile, &values.bearer}, {s.BasicUsernameFile, &values.username}, {s.BasicPasswordFile, &values.password}} {
		if field.ref == "" {
			continue
		}
		if read == nil {
			return PrometheusCredentials{}, errPrometheusCredentials
		}
		b, err := read(field.ref)
		if err != nil || len(b) > maxPrometheusSecret {
			return PrometheusCredentials{}, errPrometheusCredentials
		}
		v := strings.TrimSpace(string(b))
		if v == "" || strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return PrometheusCredentials{}, errPrometheusCredentials
		}
		*field.dst = v
	}
	if strings.Contains(values.username, ":") || strings.IndexFunc(values.bearer, unicode.IsSpace) >= 0 {
		return PrometheusCredentials{}, errPrometheusCredentials
	}
	return PrometheusCredentials{values: func() (string, string, string) {
		return values.bearer, values.username, values.password
	}}, nil
}
