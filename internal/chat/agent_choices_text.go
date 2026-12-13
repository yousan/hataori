package chat

import (
	"embed"
	"errors"
	"io/fs"
	"strings"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
)

//go:embed textcatalog/data/agentchoices.json
var agentChoicesTextFiles embed.FS

var loadAgentChoicesText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(agentChoicesTextFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// errAgentChoicesUnknown is returned when the caller could not tell which
// agents the thread may switch to. It is never shown as an empty list.
var errAgentChoicesUnknown = errors.New("the agents this thread can switch to are unknown")

// agentChoicesText composes the list of agents a thread may switch to, in
// the explicit language, for the owner's /agent without arguments.
//
// names is the caller's already authorized list of eligible agents, in the
// order to show; known reports whether the caller could determine it at
// all. Each name is shown once per entry, in order, inserted literally.
// Nothing is added or removed: not the current agent, not a configured
// default or alternative. A known empty list gives one line that says so;
// an unknown one gives an error and no text. Eligibility, language
// selection and delivery belong to the caller.
func agentChoicesText(language string, names []string, known bool) (string, error) {
	if !known {
		return "", errAgentChoicesUnknown
	}
	catalog, err := loadAgentChoicesText()
	if err != nil {
		return "", err
	}
	if len(names) == 0 {
		return catalog.Render("agentchoices.none", language, map[string]string{})
	}
	header, err := catalog.Render("agentchoices.header", language, map[string]string{})
	if err != nil {
		return "", err
	}
	lines := make([]string, 0, len(names)+1)
	lines = append(lines, header)
	for _, name := range names {
		line, err := catalog.Render("agentchoices.item", language, map[string]string{"agent": name})
		if err != nil {
			return "", err
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), nil
}
