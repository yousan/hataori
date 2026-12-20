package chat

import (
	"embed"
	"io/fs"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
)

//go:embed textcatalog/data/thread.json textcatalog/data/delivery.json textcatalog/data/file.json
var threadTextFiles embed.FS

var loadThreadText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(threadTextFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// scopeLine is the thread catalog's entry id, one without parameters, in
// the language of scope (ScopeLanguage). english is its English words,
// which the tests pin to the entry: it is the line when the language or
// the embedded catalog cannot be read, which those tests rule out.
func (f *FrontEnd) scopeLine(scope, id, english string) string {
	return f.scopeText(scope, id, english, nil)
}

// scopeText is scopeLine for an entry of the thread, delivery or file
// catalog with the parameters values.
func (f *FrontEnd) scopeText(scope, id, english string, values map[string]string) string {
	language, err := f.ScopeLanguage(scope)
	if err != nil {
		return english
	}
	catalog, err := loadThreadText()
	if err != nil {
		return english
	}
	text, err := catalog.Render(id, language, values)
	if err != nil {
		return english
	}
	return text
}
