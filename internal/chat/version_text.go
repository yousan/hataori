package chat

import (
	"context"
	"embed"
	"io/fs"
	"strconv"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
)

//go:embed textcatalog/data/version.json
var versionTextFiles embed.FS

var loadVersionText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(versionTextFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// TellOwnerUnverifiedCLI tells the owner, as TellOwner does, that a confined
// launch of agent was refused because the installed CLI is not the verified
// one. The text is in the owner's language.
func (f *FrontEnd) TellOwnerUnverifiedCLI(ctx context.Context, key, agent, installed, verified string) error {
	text, err := f.unverifiedCLIText(agent, installed, verified)
	if err != nil {
		f.Log.Warn("chat: the owner could not be told", "key", key, "err", err)
		return err
	}
	return f.TellOwner(ctx, key, text)
}

// Both versions are quoted once, as %q did; no value is read as a template.
func (f *FrontEnd) unverifiedCLIText(agent, installed, verified string) (string, error) {
	language, err := f.MessageLanguage(f.People.Owner())
	if err != nil {
		return "", err
	}
	c, err := loadVersionText()
	if err != nil {
		return "", err
	}
	return c.Render("version.confined_launch_refused", language, map[string]string{
		"agent": agent, "installed": strconv.Quote(installed), "verified": strconv.Quote(verified),
	})
}

// TellOwnerUncheckedCLI tells the owner, as TellOwner does, that the
// configured CLI of agent is a version this build has no captures of, that it
// is used all the same, and what to do when a thread fails for it. checked is
// the newest version with captures. The text is in the owner's language.
func (f *FrontEnd) TellOwnerUncheckedCLI(ctx context.Context, key, agent, version, checked string) error {
	text, err := f.uncheckedCLIText(agent, version, checked)
	if err != nil {
		f.Log.Warn("chat: the owner could not be told", "key", key, "err", err)
		return err
	}
	return f.TellOwner(ctx, key, text)
}

func (f *FrontEnd) uncheckedCLIText(agent, version, checked string) (string, error) {
	language, err := f.MessageLanguage(f.People.Owner())
	if err != nil {
		return "", err
	}
	c, err := loadVersionText()
	if err != nil {
		return "", err
	}
	return c.Render("version.unchecked_cli", language, map[string]string{"agent": agent, "version": version, "checked": checked})
}
