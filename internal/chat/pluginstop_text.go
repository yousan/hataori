package chat

import (
	"embed"
	"errors"
	"io/fs"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
	"github.com/yousan/hataori/internal/control"
)

//go:embed textcatalog/data/pluginstop.json textcatalog/data/command.json
var pluginStopFiles embed.FS

var loadPluginStopText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(pluginStopFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// The wrappers of a stopped line: an input not sent to a thread's agent,
// and a Start of which nothing was started.
const (
	stoppedNotSent = "pluginstop.not_sent"
	stoppedStart   = "command.new.refused"
)

// stoppedNotice says, in the language of scope, that an input a plugin
// stopped was not sent (wrapper stoppedNotSent) or started nothing
// (stoppedStart), which plugin stopped it and why, from the error of the
// Start or Send. The plugin's name and reason are passed through as they
// are, in either language.
func (f *FrontEnd) stoppedNotice(scope, wrapper string, err error) string {
	language, lerr := f.ScopeLanguage(scope)
	if lerr != nil {
		language = "en" // configuration is checked when it is loaded
	}
	text, rerr := renderStopped(language, wrapper, err)
	if rerr != nil {
		// The embedded catalog is checked by tests; this is not reached.
		return "a plugin stopped it."
	}
	return text
}

func renderStopped(language, wrapper string, err error) (string, error) {
	catalog, cerr := loadPluginStopText()
	if cerr != nil {
		return "", cerr
	}
	id, params := "pluginstop.unknown", map[string]string{}
	var s *control.Stopped
	if errors.As(err, &s) {
		id, params = "pluginstop.stopped", map[string]string{"plugin": s.Plugin, "reason": s.Reason}
		if s.Failed {
			id = "pluginstop.failed"
		}
	}
	line, rerr := catalog.Render(id, language, params)
	if rerr != nil {
		return "", rerr
	}
	return catalog.Render(wrapper, language, map[string]string{"reason": line})
}
