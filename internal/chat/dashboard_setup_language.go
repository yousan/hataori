package chat

import (
	"embed"
	"io/fs"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
	"github.com/yousan/hataori/internal/surface"
)

//go:embed textcatalog/data/dashboard.json
var dashboardSetupFiles embed.FS

var loadDashboardSetupText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(dashboardSetupFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// The chat-owned text of a local dashboard setup reply. Backend messages,
// reference, listen and version values, the trigger and the static setup
// help are passed in as parameters, never translated or interpreted. Known
// local setup states are translated separately for display only.
const (
	setupForbidden    = "dashboard.setup.forbidden"
	setupFailed       = "dashboard.setup.failed"
	setupChanged      = "dashboard.setup.changed"
	setupStatus       = "dashboard.setup.status"
	setupCommandRoute = "dashboard.setup.command_route"
	setupTextRoute    = "dashboard.setup.text_route"
	setupActions      = "dashboard.setup.actions"
)

// dashboardSetupPrivateLanguage is the language of setup guidance sent to
// the author of c in their direct conversation: theirs when they set one,
// else the instance's, else en.
func (f *FrontEnd) dashboardSetupPrivateLanguage(c surface.Command) string {
	name, _ := f.People.Resolve(f.from(c.Author))
	language, err := f.MessageLanguage(name)
	if err != nil {
		return "en" // configuration is checked when it is loaded
	}
	return language
}

// dashboardSetupPublicLanguage is the language of an answer in the
// conversation c was used in. Others may see it there, so it follows the
// channel, never the author.
func (f *FrontEnd) dashboardSetupPublicLanguage(c surface.Command) string {
	language, err := f.ScopeLanguage(c.Conv.Channel)
	if err != nil {
		return "en" // configuration is checked when it is loaded
	}
	return language
}

func renderDashboardSetup(language, id string, params map[string]string) string {
	catalog, err := loadDashboardSetupText()
	if err == nil {
		var text string
		if text, err = catalog.Render(id, language, params); err == nil {
			return text
		}
	}
	// The embedded catalog is checked by tests; this is not reached.
	return "Dashboard setup status is unavailable."
}
