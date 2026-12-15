package chat

import (
	"embed"
	"fmt"
	"io/fs"
	"strconv"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
	"github.com/yousan/hataori/internal/control"
)

//go:embed textcatalog/data/dashboard.json
var dashboardAccessTextFiles embed.FS

var loadDashboardAccessText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(dashboardAccessTextFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

type dashboardAccessText struct {
	catalog  *textcatalog.Catalog
	language string
	err      error
}

func newDashboardAccessText(language string, err error) *dashboardAccessText {
	t := &dashboardAccessText{language: language, err: err}
	if err == nil {
		t.catalog, t.err = loadDashboardAccessText()
	}
	return t
}

// Collect errors before delivery. Values, including backend messages, are
// substituted once and never interpreted as templates or translated prose.
func (t *dashboardAccessText) render(id string, params ...string) string {
	if t.err != nil {
		return ""
	}
	values := make(map[string]string, len(params)/2)
	for i := 0; i < len(params); i += 2 {
		values[params[i]] = params[i+1]
	}
	var text string
	text, t.err = t.catalog.Render(id, t.language, values)
	return text
}

// Only known codes are labels. Unknown values stay opaque and cannot acquire
// an approved/ready meaning through a fallback or template interpretation.
func (t *dashboardAccessText) state(value string) string {
	switch value {
	case "pending", "approved", "denied", "revoked", "superseded", "authorization_changed", "not_recorded":
		return t.render("dashboard.state." + value)
	default:
		return value
	}
}

func (t *dashboardAccessText) notification(value string) string {
	switch value {
	case "queue_full", "superseded", "deferred", "delivery_unknown", "retry_exhausted", "delivered", "not_delivered", "owner_unreachable", "queued", "sending":
		return t.render("dashboard.notification." + value)
	default:
		return value
	}
}

func (t *dashboardAccessText) status(s control.DashboardSetupStatus, commands bool, trigger string) string {
	text := s.Message
	if s.Reference != "" {
		text = t.render("dashboard.access.status", "reference", s.Reference,
			"scopeQuoted", fmt.Sprintf("%q", s.Scope), "route", s.Route, "version", s.Version,
			"state", t.state(s.State), "approved", strconv.FormatBool(s.Granted),
			"listenerReady", strconv.FormatBool(s.Ready), "notification", t.notification(s.Notification),
			"outcome", t.notification(s.NotificationOutcome), "attempts", strconv.Itoa(s.Attempts), "message", s.Message)
	}
	if s.RetryAt != 0 {
		text += t.render("dashboard.access.retry_at", "retryAt", strconv.FormatInt(s.RetryAt, 10))
	}
	routeID := "dashboard.access.command_route"
	var params []string
	if !commands {
		routeID = "dashboard.access.text_route"
		params = []string{"trigger", trigger}
	}
	route := t.render(routeID, params...)
	return text + t.render("dashboard.access.resume_help", "route", route)
}
