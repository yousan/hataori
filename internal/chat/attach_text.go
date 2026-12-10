package chat

import (
	"embed"
	"io/fs"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
)

//go:embed textcatalog/data/command.json
var commandTextFiles embed.FS

var loadCommandText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(commandTextFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// attachLine is the command catalog's /attach entry id in the language of
// channel, the one the line is posted in (ScopeLanguage: a channel that is
// no scope gets the instance's), with the entry's params. english is the line's English words, which the
// command catalog's tests pin to the entry: it is the line when the
// language or the embedded catalog cannot be read.
func (f *FrontEnd) attachLine(channel, id string, params map[string]string, english string) string {
	language, err := f.ScopeLanguage(channel)
	if err != nil {
		return english
	}
	catalog, err := loadCommandText()
	if err != nil {
		return english
	}
	text, err := catalog.Render(id, language, params)
	if err != nil {
		return english
	}
	return text
}
