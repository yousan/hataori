package chat

import (
	"embed"
	"errors"
	"io/fs"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/chat/textcatalog"
)

//go:embed textcatalog/data/login.json
var loginTextFiles embed.FS

var loadLoginText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(loginTextFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// loginTextComposer formats only in-memory text. Its caller selects the
// recipient and retains responsibility for ephemeral delivery and action tokens.
type loginTextComposer struct {
	catalog  *textcatalog.Catalog
	language string
}

func newLoginTextComposer(language string) (*loginTextComposer, error) {
	if language != "en" && language != "ja" {
		return nil, errors.New("login text: unsupported language")
	}
	catalog, err := loadLoginText()
	if err != nil {
		return nil, err
	}
	return &loginTextComposer{catalog: catalog, language: language}, nil
}

// loginOutagePresentation contains normalized presentation facts, without
// recipient, outage identity or relay objects. ConfigDirectory is already
// wrapped for verbatim display by the caller. Threads are already formatted
// (for example, "#1 title" or "#2" when a title is unavailable), in display order.
// State is start, restored, no-relay, link, expired or failed, after the caller
// applies the producer's closed/disabled/link/outcome precedence.
type loginOutagePresentation struct {
	Agent, Instance, ConfigDirectory string
	Threads                          []string
	State                            string
	Link, Code, Detail               string
	Deadline                         time.Time
	NoCode                           bool
}

type loginOutageText struct {
	Text         string
	NewLinkLabel string // empty when the producer offers no button
}

func (c *loginTextComposer) outage(p loginOutagePresentation) (loginOutageText, error) {
	switch p.State {
	case "start", "restored", "no-relay", "expired", "failed":
	case "link":
		if p.Link == "" {
			return loginOutageText{}, errors.New("login text: missing link")
		}
	default:
		return loginOutageText{}, errors.New("login text: invalid outage state")
	}
	var b strings.Builder
	var renderErr error
	line := func(id string, params map[string]string) {
		if renderErr != nil {
			return
		}
		var text string
		text, renderErr = c.catalog.Render(id, c.language, params)
		b.WriteString(text)
		b.WriteByte('\n')
	}
	line("login.outage.logged_out", map[string]string{"agent": p.Agent, "instance": p.Instance})
	if p.ConfigDirectory != "" {
		line("login.outage.config_dir", map[string]string{"dir": p.ConfigDirectory})
	}
	line("login.outage.stopped_threads", map[string]string{"count": strconv.Itoa(len(p.Threads))})
	for i, name := range p.Threads {
		if i == maxListed {
			line("login.outage.more_threads", map[string]string{"count": strconv.Itoa(len(p.Threads) - maxListed)})
			break
		}
		b.WriteString("- " + name + "\n")
	}
	switch p.State {
	case "restored":
		line("login.outage.logged_in", nil)
	case "no-relay":
		line("login.outage.no_relay", nil)
	case "link":
		line("login.outage.sign_in", map[string]string{"link": p.Link})
		if p.Code != "" {
			line("login.outage.show_code", map[string]string{"code": p.Code})
		}
		id := "login.outage.send_code_until"
		if p.NoCode {
			id = "login.outage.no_code_until"
		}
		line(id, map[string]string{"time": p.Deadline.UTC().Format("15:04 UTC")})
	case "expired":
		line("login.outage.expired", nil)
	case "failed":
		line("login.outage.failed", map[string]string{"detail": p.Detail})
	case "start":
		line("login.outage.start", nil)
	}
	if renderErr != nil {
		return loginOutageText{}, renderErr
	}
	result := loginOutageText{Text: strings.TrimRight(b.String(), "\n")}
	if p.State != "restored" && p.State != "no-relay" {
		var err error
		result.NewLinkLabel, err = c.catalog.Render("login.button.new_link", c.language, nil)
		if err != nil {
			return loginOutageText{}, err
		}
	}
	return result, nil
}

// reply formats existing code replies and new-link errors. Only known IDs
// are accepted, so an invalid ID or parameter cannot be echoed in diagnostics.
func (c *loginTextComposer) reply(id string, params map[string]string) (string, error) {
	switch id {
	case "login.reply.refused", "login.reply.logged_in", "login.reply.failed",
		"login.direct.code_not_taken", "login.direct.not_waiting", "login.direct.several_waiting",
		"login.direct.not_a_code", "login.direct.no_new_link":
		return c.catalog.Render(id, c.language, params)
	default:
		return "", errors.New("login text: invalid reply ID")
	}
}
