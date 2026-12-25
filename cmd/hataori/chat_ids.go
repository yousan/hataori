package main

import (
	"fmt"
	"log/slog"
	"slices"

	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/surface"
)

// scopeKey is the config key of the channel of the i-th scope.
func scopeKey(i int) string { return fmt.Sprintf("scopes[%d].key", i) }

// checkChatIDs checks the ids of channels and people in the config that a
// driver can tell from any other text (surface.IDChecker), as when a name or
// the example's placeholder stands where the id should. A channel or a
// person with such an id is never matched, without another sign of it.
//
// It returns an error, which ends the start, only when nothing can come of
// the chat: the config has one driver, no dashboard and none of the desktop
// app's local work, and either all its enabled channels or all its people
// have such an id. Otherwise it logs one line for each, and what the others
// do goes on.
func checkChatIDs(cfg *instance.Config, drivers map[string]surface.Driver, lg *slog.Logger) error {
	only := len(drivers) == 1 && cfg.Dashboard == nil &&
		!slices.ContainsFunc(cfg.Scopes, func(s instance.Scope) bool { return s.Client == desktopLocalClient })
	var channels, persons idCheck
	for i, s := range cfg.Scopes {
		if c, ok := drivers[s.Client].(surface.IDChecker); ok && s.Enabled && !s.Unlisted {
			channels.add(scopeKey(i), c.CheckChannelID(s.Key))
		}
	}
	// The old form's owner is one id for every service: one of them knowing
	// it is enough.
	known := map[string]bool{}
	for _, id := range cfg.ChatIDs {
		if c, ok := drivers[id.Client].(surface.IDChecker); !ok || c.CheckPersonID(id.ID) == nil {
			known[id.Key] = true
		}
	}
	for _, id := range cfg.ChatIDs {
		c, ok := drivers[id.Client].(surface.IDChecker)
		if !ok {
			continue
		}
		err := c.CheckPersonID(id.ID)
		if err != nil && known[id.Key] {
			continue
		}
		persons.add(id.Key, err)
	}
	for _, c := range []idCheck{channels, persons} {
		if only && c.good == 0 && len(c.bad) > 0 {
			return fmt.Errorf("config: key %q: %w", c.bad[0].key, c.bad[0].err)
		}
	}
	for _, c := range []idCheck{channels, persons} {
		for _, b := range c.bad {
			lg.Error("config: " + b.key + ": " + b.err.Error())
		}
	}
	return nil
}

// idCheck is what the check of one kind of ids found.
type idCheck struct {
	good int
	bad  []badID
}

type badID struct {
	key string
	err error
}

func (c *idCheck) add(key string, err error) {
	if err == nil {
		c.good++
		return
	}
	c.bad = append(c.bad, badID{key, err})
}
