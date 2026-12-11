package chat

import (
	"embed"
	"io/fs"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
	"github.com/yousan/hataori/internal/surface"
)

//go:embed textcatalog/data/dashboard.json
var dashboardDecisionLanguageFiles embed.FS

var loadDashboardDecisionLanguage = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(dashboardDecisionLanguageFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// Resolve the private recipient from the authenticated author, independently
// of the requester's displayed identity. Language selection grants no access.
func (f *FrontEnd) dashboardDecisionLanguage(c surface.Command, id string, params map[string]string, fallback string) string {
	person, _ := f.People.Resolve(f.from(c.Author))
	language, err := f.MessageLanguage(person)
	if err != nil {
		return fallback
	}
	catalog, err := loadDashboardDecisionLanguage()
	if err != nil {
		return fallback
	}
	text, err := catalog.Render(id, language, params)
	if err != nil {
		return fallback
	}
	return text
}
