package discord

import (
	"errors"
	"fmt"
	"net/http"
	"path"

	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	"github.com/gorilla/websocket"

	"github.com/yousan/hataori/internal/desktopstate/tokenfile"
	"github.com/yousan/hataori/internal/surface"
)

// misconfigured is something a person has to put right before the bot can
// connect: a surface.ErrMisconfigured whose text is only what to do.
type misconfigured string

func (e misconfigured) Error() string        { return string(e) }
func (e misconfigured) Is(target error) bool { return target == surface.ErrMisconfigured }

// tokenPath is the token file for a person who looks for it in the
// instance's root.
func tokenPath(name string) string { return "config/" + name }

// badToken is the error for a token Discord does not take. file is where it
// was read from; the token itself is never in the text.
func badToken(file string) error {
	if tokenfile.Is(path.Base(file)) {
		return misconfigured("Discord does not take the bot token that was saved when the desktop app was connected to Discord, " +
			"and that connection cannot be given a new one yet: Discord stays off; leave " + file +
			" as it is, as hataori does not start with a changed one")
	}
	where := "the file that drivers.discord.token_file names"
	if file != "" {
		where = file + " (drivers.discord.token_file)"
	}
	return misconfigured("Discord does not take the bot token in " + where +
		": put the bot's current token there and start hataori again; " +
		"Discord Developer Portal > your application > Bot > Reset Token shows a new one")
}

// tokenRefused reports whether err is Discord saying that it does not take
// the token. An answer without Discord's message is of something in between,
// and may pass.
func tokenRefused(err error) bool {
	var re *rest.Error
	return errors.As(err, &re) && re.Response != nil && re.Response.StatusCode == http.StatusUnauthorized && re.Message != ""
}

// gatewayRefused is the error that says what to change when the gateway
// closed the connection with err for the settings, and nil for any other
// err. Once a session has begun it wraps no surface.ErrMisconfigured, so
// that a running instance goes on and tries again.
func (d *Driver) gatewayRefused(err error) error {
	var c *websocket.CloseError
	if !errors.As(err, &c) {
		return nil
	}
	var fix error
	switch c.Code {
	case gateway.CloseEventCodeAuthenticationFailed.Code:
		fix = badToken(d.identity.tokenFile)
	case gateway.CloseEventCodeDisallowedIntent.Code:
		fix = misconfigured("Discord refuses the connection because the bot's Message Content Intent is off (close code 4014): " +
			"turn on Discord Developer Portal > your application > Bot > Privileged Gateway Intents > Message Content Intent, save, and start hataori again")
	default:
		return nil
	}
	d.mu.Lock()
	ran := !d.session.IsZero()
	d.mu.Unlock()
	if ran {
		return fmt.Errorf("discord: the gateway closed: %v", fix)
	}
	return fix
}

// hinted adds to a refused look at a channel, or a refused opening of a
// thread in it, what a person can do about it.
func hinted(err error) error {
	var e *Error
	if !errors.As(err, &e) {
		return err
	}
	switch e.Code {
	case codeUnknownChannel:
		e.Hint = "no channel has this id: " + copyChannel
	case codeMissingAccess:
		e.Hint = "the bot cannot see this channel: check the id, invite the bot to the channel's server, and give its role View Channel in the channel"
	case codeMissingPerms:
		e.Hint = "give the bot's role Create Public Threads and Send Messages in Threads in this channel"
	}
	return err
}

// Where a person finds an id.
const (
	developerMode = "turn on User Settings > Advanced > Developer Mode in Discord, then "
	copyChannel   = developerMode + "right-click the channel > Copy Channel ID"
	copyPerson    = developerMode + "right-click the person > Copy User ID"
)

// CheckChannelID refuses a text that is no Discord id (surface.IDChecker).
func (d *Driver) CheckChannelID(id string) error {
	return checkID(id, "Discord channel id", copyChannel)
}

// CheckPersonID refuses a text that is no Discord id (surface.IDChecker).
func (d *Driver) CheckPersonID(id string) error {
	return checkID(id, "Discord user id", copyPerson)
}

func checkID(id, what, find string) error {
	if n, err := snowflake.Parse(id); err != nil || n == 0 {
		return fmt.Errorf("'%s' is not a %s, which is a number: %s", id, what, find)
	}
	return nil
}

// Warnings are what New found in the settings that works but should be
// changed (surface.Warner).
func (d *Driver) Warnings() []string { return d.warnings }
