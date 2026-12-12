package chat

import (
	"embed"
	"io/fs"
	"strconv"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
	"github.com/yousan/hataori/internal/control"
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

// commandLine is the command catalog's entry id in the language of
// channel, the one the line is posted in (ScopeLanguage: a channel that is
// no scope gets the instance's), with the entry's params. english is the
// line's English words, which the command catalog's tests pin to the
// entry: it is the line when the language or the embedded catalog cannot
// be read.
func (f *FrontEnd) commandLine(channel, id string, params map[string]string, english string) string {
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

// commandState is a thread state in the language of channel: one of
// control's known states through its command.state entry, anything else
// as it is, never guessed to be a known state.
func (f *FrontEnd) commandState(channel string, state control.State) string {
	if !knownState(state) {
		return string(state)
	}
	return f.commandLine(channel, "command.state."+string(state), map[string]string{}, string(state))
}

// threadParam is the thread parameter of a command catalog entry.
func threadParam(id control.ThreadID) map[string]string {
	return map[string]string{"thread": strconv.FormatInt(int64(id), 10)}
}
