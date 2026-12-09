package chat

import (
	"embed"
	"io/fs"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
	"github.com/yousan/hataori/internal/surface"
)

//go:embed textcatalog/data/dashboard.json
var dashboardLinkFiles embed.FS

var loadDashboardLinkText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(dashboardLinkFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// The fixed wrappers of a sign-in request that made no link. The three that
// end in setup help take it as their help parameter, unchanged.
const (
	linkApprovalUnavailable = "dashboard.link.approval_unavailable"
	linkRequestAccess       = "dashboard.link.request_access"
	linkForbidden           = "dashboard.link.forbidden"
	linkDMFailed            = "dashboard.link.dm_failed"
	linkNoDashboard         = "dashboard.link.no_dashboard"
	linkListenerUnavailable = "dashboard.link.listener_unavailable"
	linkInvalidURL          = "dashboard.link.invalid_url"
)

// dashboardLinkPrivate renders wrapper id for the requester of c, for their
// direct conversation: in their configured language, else the instance's.
// help is inserted as it is, never translated or interpreted.
func (f *FrontEnd) dashboardLinkPrivate(c surface.Command, id, help string) string {
	name, _ := f.People.Resolve(f.from(c.Author))
	language, err := f.MessageLanguage(name)
	return renderDashboardLink(language, err, id, help)
}

// dashboardLinkPublic renders wrapper id for an answer in the conversation
// c was used in. Where the driver cannot answer privately others see it, so
// it follows the channel's language, never the requester's, and carries no
// private value.
func (f *FrontEnd) dashboardLinkPublic(c surface.Command, id string) string {
	language, err := f.ScopeLanguage(c.Conv.Channel)
	return renderDashboardLink(language, err, id, "")
}

func renderDashboardLink(language string, lerr error, id, help string) string {
	if lerr != nil {
		language = "en" // configuration is checked when it is loaded
	}
	var params map[string]string
	if help != "" {
		params = map[string]string{"help": help}
	}
	catalog, err := loadDashboardLinkText()
	if err == nil {
		var text string
		if text, err = catalog.Render(id, language, params); err == nil {
			return text
		}
	}
	// The embedded catalog is checked by tests; this is not reached.
	return "No dashboard sign-in link was made."
}
