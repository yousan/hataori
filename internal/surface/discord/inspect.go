package discord

import (
	order "cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"

	"github.com/yousan/hataori/internal/surface"
)

// Inspector looks at a bot from outside, for the first setup and its check:
// who the bot is, whose it is, which servers and channels it is in and what
// it may do there. It only reads, and needs no config and no gateway
// connection. No error it returns holds the token.
type Inspector struct {
	// URL is the REST API's address; the service's own unless a test
	// changes it.
	URL   string
	token string
	http  *http.Client
	sleep func(context.Context, time.Duration) error
}

// ErrToken is the answer to a token the service does not accept.
var ErrToken = errors.New("Discord does not accept this bot token")

// maxInspect bounds one response: a server has up to 500 channels, each with
// its own permission rules.
const maxInspect = 16 << 20

// neededPermissions are what the bot needs in a channel it serves, as the
// comment of Intents says, with the names Discord's own settings show.
var neededPermissions = []struct {
	bit  discord.Permissions
	name string
}{
	{discord.PermissionViewChannel, "View Channel"},
	{discord.PermissionReadMessageHistory, "Read Message History"},
	{discord.PermissionCreatePublicThreads, "Create Public Threads"},
	{discord.PermissionSendMessagesInThreads, "Send Messages in Threads"},
	{discord.PermissionAttachFiles, "Attach Files"},
	{discord.PermissionAddReactions, "Add Reactions"},
}

// Application flags: the Message Content switch is on, for a verified
// application and for one that is not.
const (
	flagMessageContent        = 1 << 18
	flagMessageContentLimited = 1 << 19
)

// Person is a Discord account: the bot, or a person.
type Person struct{ ID, Name string }

// Application is what the setup needs of the bot's application.
type Application struct {
	ID string
	// Owners are the people it may belong to: one, or the members of the
	// team that owns it.
	Owners []Person
	// MessageContent is whether the bot may read the text of messages.
	MessageContent bool
	// CodeGrant is the switch "Requires OAuth2 Code Grant", with which
	// InviteURL does not work.
	CodeGrant bool
}

// Server is a server the bot is in.
type Server struct {
	ID, Name    string
	permissions discord.Permissions // the bot's, before a channel's own rules
}

// Channel is one channel of a server.
type Channel struct {
	ID, Name string
	Category string // the name it is listed under; empty for none
	Text     bool   // an ordinary text channel
	// Missing names the permissions the bot needs there and does not have.
	Missing []string
}

// Visible is whether the bot can see the channel at all.
func (c Channel) Visible() bool { return !slices.Contains(c.Missing, neededPermissions[0].name) }

// NewInspector is an Inspector for the bot that token belongs to. It refuses
// what cannot be a token, without asking the service.
func NewInspector(token string) (*Inspector, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("the bot token is empty")
	}
	if len(token) > 4096 || strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return nil, errors.New("this is not a bot token: a token is one word of letters, digits, dots, - and _")
	}
	return &Inspector{
		URL:   fmt.Sprintf("%sv%d", rest.API, rest.Version),
		token: token,
		http: &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
		sleep: func(ctx context.Context, d time.Duration) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(d):
				return nil
			}
		},
	}, nil
}

// InspectDriver is an Inspector with the token of d, and the id of the bot
// its config names; false when d is not this package's driver.
func InspectDriver(d surface.Driver) (*Inspector, string, bool) {
	own, ok := d.(*Driver)
	if !ok {
		return nil, "", false
	}
	i, err := NewInspector(own.token)
	if err != nil {
		return nil, "", false
	}
	return i, own.botID.String(), true
}

// get reads path into out. A rate limit is waited out a few times.
func (i *Inspector) get(ctx context.Context, path string, out any) error {
	for try := 0; ; try++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, i.URL+path, nil)
		if err != nil {
			return errors.New("cannot ask Discord")
		}
		req.Header.Set("Authorization", "Bot "+i.token)
		req.Header.Set("User-Agent", "DiscordBot (https://github.com/yousan/hataori, 1)")
		res, err := i.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var ue *url.Error
			if errors.As(err, &ue) {
				err = ue.Err // without the address
			}
			return fmt.Errorf("cannot reach Discord: %w", err)
		}
		body, err := io.ReadAll(io.LimitReader(res.Body, maxInspect+1))
		res.Body.Close()
		switch {
		case res.StatusCode == http.StatusUnauthorized:
			return ErrToken
		case res.StatusCode == http.StatusTooManyRequests && try < 4:
			wait, err := strconv.ParseFloat(res.Header.Get("Retry-After"), 64)
			if err != nil || wait < 0 || wait > 60 {
				return errors.New("Discord asks to wait before it answers again; try again in a few minutes")
			}
			if err := i.sleep(ctx, time.Duration(wait*float64(time.Second))+100*time.Millisecond); err != nil {
				return err
			}
			continue
		case res.StatusCode != http.StatusOK:
			return fmt.Errorf("Discord answered with an error (HTTP status %d)", res.StatusCode)
		case err != nil:
			return fmt.Errorf("cannot read Discord's answer: %w", err)
		case len(body) > maxInspect:
			return errors.New("Discord's answer is too long")
		}
		if err := json.Unmarshal(body, out); err != nil {
			return errors.New("Discord's answer is not in the form this version of hataori knows")
		}
		return nil
	}
}

type inspectedUser struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Bot      bool   `json:"bot"`
}

// Bot is the bot the token belongs to.
func (i *Inspector) Bot(ctx context.Context) (Person, error) {
	var u inspectedUser
	if err := i.get(ctx, "/users/@me", &u); err != nil {
		return Person{}, err
	}
	if u.ID == "" || !u.Bot {
		return Person{}, errors.New("this token does not belong to a bot")
	}
	return Person{ID: u.ID, Name: u.Username}, nil
}

// Application is the application the bot belongs to.
func (i *Inspector) Application(ctx context.Context) (Application, error) {
	var a struct {
		ID        string         `json:"id"`
		Flags     int64          `json:"flags"`
		CodeGrant bool           `json:"bot_require_code_grant"`
		Owner     *inspectedUser `json:"owner"`
		Team      *struct {
			Members []struct {
				State int           `json:"membership_state"`
				User  inspectedUser `json:"user"`
			} `json:"members"`
		} `json:"team"`
	}
	if err := i.get(ctx, "/applications/@me", &a); err != nil {
		return Application{}, err
	}
	out := Application{ID: a.ID, CodeGrant: a.CodeGrant,
		MessageContent: a.Flags&(flagMessageContent|flagMessageContentLimited) != 0}
	if a.Team != nil {
		// "owner" is then an account that stands for the team, not a person.
		const accepted = 2
		for _, m := range a.Team.Members {
			if m.State == accepted && m.User.ID != "" {
				out.Owners = append(out.Owners, Person{ID: m.User.ID, Name: m.User.Username})
			}
		}
	} else if a.Owner != nil && a.Owner.ID != "" {
		out.Owners = []Person{{ID: a.Owner.ID, Name: a.Owner.Username}}
	}
	return out, nil
}

// Servers are the servers the bot is in, in the order they were made.
func (i *Inspector) Servers(ctx context.Context) ([]Server, error) {
	const page = 200
	var out []Server
	for after := "0"; ; {
		var got []struct {
			ID          string              `json:"id"`
			Name        string              `json:"name"`
			Permissions discord.Permissions `json:"permissions"`
		}
		path := "/users/@me/guilds"
		if after != "0" {
			path += "?after=" + url.QueryEscape(after)
		}
		if err := i.get(ctx, path, &got); err != nil {
			return nil, err
		}
		for _, g := range got {
			out = append(out, Server{ID: g.ID, Name: g.Name, permissions: g.Permissions})
		}
		if len(got) < page || got[len(got)-1].ID == after {
			return out, nil
		}
		after = got[len(got)-1].ID
	}
}

type inspectedChannel struct {
	ID         string  `json:"id"`
	Type       int     `json:"type"`
	Name       string  `json:"name"`
	Position   int     `json:"position"`
	Parent     *string `json:"parent_id"`
	Overwrites []struct {
		ID    string              `json:"id"`
		Type  int                 `json:"type"` // 0 a role, 1 a member
		Allow discord.Permissions `json:"allow"`
		Deny  discord.Permissions `json:"deny"`
	} `json:"permission_overwrites"`
}

// Channels are the server's channels in the order Discord shows them, except
// categories, each with what the bot with id bot lacks there. A channel the
// bot cannot see may be left out by the service.
func (i *Inspector) Channels(ctx context.Context, s Server, bot string) ([]Channel, error) {
	var got []inspectedChannel
	if err := i.get(ctx, "/guilds/"+url.PathEscape(s.ID)+"/channels", &got); err != nil {
		return nil, err
	}
	var member struct {
		Roles []string `json:"roles"`
	}
	if err := i.get(ctx, "/guilds/"+url.PathEscape(s.ID)+"/members/"+url.PathEscape(bot), &member); err != nil {
		return nil, err
	}
	const text, category = 0, 4
	type place struct {
		id, name string
		position int
	}
	categories := map[string]place{}
	for _, c := range got {
		if c.Type == category {
			categories[c.ID] = place{c.ID, c.Name, c.Position}
		}
	}
	under := func(c inspectedChannel) place {
		if c.Parent != nil {
			if p, ok := categories[*c.Parent]; ok {
				return p
			}
		}
		return place{position: -1} // channels under no category come first
	}
	slices.SortStableFunc(got, func(a, b inspectedChannel) int {
		x, y := under(a), under(b)
		return order.Or(order.Compare(x.position, y.position), byID(x.id, y.id),
			order.Compare(a.Position, b.Position), byID(a.ID, b.ID))
	})
	var out []Channel
	for _, c := range got {
		if c.Type == category {
			continue
		}
		out = append(out, Channel{ID: c.ID, Name: c.Name, Category: under(c).name, Text: c.Type == text,
			Missing: missing(channelPermissions(s, c, bot, member.Roles))})
	}
	return out, nil
}

// byID orders by id, which is how Discord orders what has the same position.
func byID(a, b string) int { // decimal numbers without leading zeros
	return order.Or(order.Compare(len(a), len(b)), order.Compare(a, b))
}

// channelPermissions are the bot's permissions in c: the server's, changed by
// the channel's rules for everyone, then for the bot's roles together, then
// for the bot itself.
// https://docs.discord.com/developers/topics/permissions#permission-overwrites
func channelPermissions(s Server, c inspectedChannel, bot string, roles []string) discord.Permissions {
	p := s.permissions
	if p.Has(discord.PermissionAdministrator) {
		return discord.PermissionsAll
	}
	var roleAllow, roleDeny, ownAllow, ownDeny discord.Permissions
	for _, o := range c.Overwrites {
		switch {
		case o.Type == 0 && o.ID == s.ID: // the role of everyone has the server's id
			p = p&^o.Deny | o.Allow
		case o.Type == 0 && slices.Contains(roles, o.ID):
			roleAllow |= o.Allow
			roleDeny |= o.Deny
		case o.Type == 1 && o.ID == bot:
			ownAllow, ownDeny = o.Allow, o.Deny
		}
	}
	p = p&^roleDeny | roleAllow
	return p&^ownDeny | ownAllow
}

func missing(p discord.Permissions) []string {
	var out []string
	for _, n := range neededPermissions {
		if !p.Has(n.bit) {
			out = append(out, n.name)
		}
	}
	return out
}

// InviteURL is the page where a person adds the bot to a server with the
// permissions it needs, and no other.
func (a Application) InviteURL() string {
	var p discord.Permissions
	for _, n := range neededPermissions {
		p |= n.bit
	}
	return "https://discord.com/oauth2/authorize?client_id=" + url.QueryEscape(a.ID) +
		"&scope=bot+applications.commands&permissions=" + strconv.FormatInt(int64(p), 10)
}

// SettingsURL is the page of the bot's switches, Message Content among them.
func (a Application) SettingsURL() string {
	return "https://discord.com/developers/applications/" + url.PathEscape(a.ID) + "/bot"
}
