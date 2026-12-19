package chat

import (
	"embed"
	"io/fs"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
)

//go:embed textcatalog/data/file.json
var fileTextFiles embed.FS

var loadFileText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(fileTextFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// fileNotice is the file catalog's entry id, the outgoing notice that says a
// file was not posted, in the language of scope (ScopeLanguage): the scope's
// language when set, else the instance's, else en. english is its English
// words, which the tests pin to the entry: it is the line when the language
// or the embedded catalog cannot be read, which those tests rule out.
//
// values are the entry's parameters, as the producer already formatted
// them: a file name is opaque text, and the two sizes are size()'s.
func (f *FrontEnd) fileNotice(scope, id, english string, values map[string]string) string {
	language, err := f.ScopeLanguage(scope)
	if err != nil {
		return english
	}
	catalog, err := loadFileText()
	if err != nil {
		return english
	}
	text, err := catalog.Render(id, language, values)
	if err != nil {
		return english
	}
	return text
}
