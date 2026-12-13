package chat

import (
	"embed"
	"io/fs"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
)

//go:embed textcatalog/data/activity.json
var activityTextFiles embed.FS

var loadActivityText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(activityTextFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// activityLine is the activity catalog's entry id, one without parameters,
// in the language of scope (ScopeLanguage), as scopeLine is for the thread
// catalog. english stays a literal at the caller: the catalog's tests pin
// each entry's English to it there. It is the line when the language or
// the embedded catalog cannot be read.
func (f *FrontEnd) activityLine(scope, id, english string) string {
	language, err := f.ScopeLanguage(scope)
	if err != nil {
		return english
	}
	catalog, err := loadActivityText()
	if err != nil {
		return english
	}
	text, err := catalog.Render(id, language, nil)
	if err != nil {
		return english
	}
	return text
}
