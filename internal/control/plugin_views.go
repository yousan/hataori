package control

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Plugin views carry data, never markup or executable dashboard code.
const (
	MaxPluginViewPoints = 1024
	MaxPluginViewHosts  = 8
	MaxPluginViewBytes  = 1 << 20
	MaxPluginViewRange  = 7 * 24 * 60 * 60 // UTC seconds
	OpPluginView        = "plugin_view"
)

var (
	ErrPluginViewQuery       = errors.New("invalid plugin view query")
	ErrPluginViewUnavailable = errors.New("plugin view unavailable")
)

type PluginViewTitle struct {
	EN string `json:"en"`
	JA string `json:"ja"`
}

type PluginViewMetric struct {
	ID    string          `json:"id"`
	Title PluginViewTitle `json:"title"`
}

// Plugin is filled from the effective grant, not a manifest's view object.
type PluginView struct {
	Plugin   string             `json:"plugin"`
	ID       string             `json:"id"`
	Title    PluginViewTitle    `json:"title"`
	Audience string             `json:"audience"`
	Metrics  []PluginViewMetric `json:"metrics,omitempty"`
}

type PluginViewQuery struct {
	Metric string `json:"metric"`
	From   int64  `json:"from"`
	To     int64  `json:"to"`
	Step   int64  `json:"step"`
	Host   string `json:"host,omitempty"`
}

type PluginViewRequest struct {
	Plugin string          `json:"plugin"`
	View   string          `json:"view"`
	Query  PluginViewQuery `json:"query"`
}

// PluginViewCall is sent on the existing token-bound plugin connection.
// It contains no principal, prompt, terminal output or conversation text.
type PluginViewCall struct {
	View  string          `json:"view"`
	Query PluginViewQuery `json:"query"`
	Left  int64           `json:"left"`
}

type PluginViewPoint struct {
	At     int64    `json:"at"`
	Value  *float64 `json:"value"`
	Status string   `json:"status"`
	Reason string   `json:"reason,omitempty"`
}

type PluginViewSeries struct {
	Host   string            `json:"host"`
	Points []PluginViewPoint `json:"points"`
}

type PluginViewData struct {
	Metric string             `json:"metric"`
	Unit   string             `json:"unit"`
	Series []PluginViewSeries `json:"series"`
	Status string             `json:"status"`
	Reason string             `json:"reason,omitempty"`
}

// PluginDashboard is supplied by the daemon's effective grants/dispatcher.
// The core checks the current exact grant before AND after any data read.
type PluginDashboard interface {
	Views() []PluginView
	Granted(plugin, view string) bool
	Read(context.Context, PluginViewRequest) (PluginViewData, error)
}

func pluginLabel(s string, limit int) bool {
	return len(s) <= limit && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

func ValidPluginViewTitle(t PluginViewTitle) bool {
	return strings.TrimSpace(t.EN) != "" && strings.TrimSpace(t.JA) != "" && pluginLabel(t.EN, 256) && pluginLabel(t.JA, 256)
}

// ValidPluginMetric permits identifiers, not a query language or a URL.
func ValidPluginMetric(s string) bool {
	return len(s) > 0 && len(s) <= 64 && s[0] >= 'a' && s[0] <= 'z' && !strings.ContainsFunc(s, func(c rune) bool {
		return !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.')
	})
}

func (q PluginViewQuery) Validate() error {
	if q.Metric != "" && !ValidPluginMetric(q.Metric) || !pluginLabel(q.Host, 128) || q.From < 0 || q.To < q.From || q.To-q.From > MaxPluginViewRange || q.Step <= 0 {
		return errors.New("invalid plugin view query")
	}
	if (q.To-q.From)/q.Step+1 > MaxPluginViewPoints {
		return errors.New("plugin view query exceeds point limit; choose a larger step")
	}
	return nil
}

func pluginReason(s string) bool {
	return len(s) <= 64 && !strings.ContainsFunc(s, func(c rune) bool { return !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') })
}

// Validate rejects unbounded/misbound data. Missing samples remain gaps:
// neither this boundary nor the renderer interpolates or fills with zero.
func (d PluginViewData) Validate(q PluginViewQuery) error {
	bad := errors.New("invalid plugin view data")
	if q.Validate() != nil || !ValidPluginMetric(d.Metric) || q.Metric != "" && d.Metric != q.Metric || !pluginLabel(d.Unit, 32) || !pluginReason(d.Reason) || d.Series == nil || len(d.Series) > MaxPluginViewHosts {
		return bad
	}
	switch d.Status {
	case "ok", "partial", "unavailable", "unsupported":
	default:
		return bad
	}
	if d.Status == "ok" && len(d.Series) == 0 {
		return bad
	}
	hosts := map[string]bool{}
	for _, s := range d.Series {
		if s.Host == "" || !pluginLabel(s.Host, 128) || hosts[s.Host] || q.Host != "" && s.Host != q.Host || s.Points == nil || len(s.Points) > MaxPluginViewPoints {
			return bad
		}
		hosts[s.Host] = true
		previous := int64(-1)
		for _, p := range s.Points {
			if p.At < q.From || p.At > q.To || p.At <= previous || (p.At-q.From)%q.Step != 0 || !pluginReason(p.Reason) {
				return bad
			}
			previous = p.At
			switch p.Status {
			case "ok":
				if p.Value == nil || math.IsNaN(*p.Value) || math.IsInf(*p.Value, 0) {
					return bad
				}
			case "missing", "unsupported", "unavailable":
				if p.Value != nil {
					return bad
				}
			default:
				return bad
			}
		}
	}
	b, err := json.Marshal(d)
	if err != nil || len(b) > MaxPluginViewBytes {
		return bad
	}
	return nil
}
