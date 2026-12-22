package discord

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gorilla/websocket"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"

	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
)

// DesktopAccount is evidence from an authenticated live gateway, never an ID
// typed by the local user. It is still not management consent.
type DesktopAccount struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type DesktopProof struct {
	Account DesktopAccount `json:"account"`
	Bot     string         `json:"bot"`
	Channel string         `json:"channel"`
}

// VerifyDesktop listens only during an explicit, bounded desktop connection
// attempt. It registers no commands, posts nothing, and grants no authority.
func VerifyDesktop(ctx context.Context, token, channel, challenge string, ready func(string)) (DesktopProof, error) {
	return verifyDesktop(ctx, token, channel, challenge, ready, fmt.Sprintf("%sv%d", rest.API, rest.Version), gateway.URL)
}

func verifyDesktop(ctx context.Context, token, channel, challenge string, ready func(string), restURL, gatewayURL string) (DesktopProof, error) {
	var result DesktopProof
	ch, err := snowflake.Parse(channel)
	if err != nil || ch == 0 || len(token) == 0 || len(token) > 4096 || strings.ContainsAny(token, "\r\n\x00") || len(challenge) < 1 || len(challenge) > 256 {
		return result, errors.New("discord: invalid verification request")
	}
	// Discover the actual bot, rather than accepting an entered bot/user ID.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, restURL+"/users/@me", nil)
	if err != nil {
		return result, errors.New("discord: verification unavailable")
	}
	req.Header.Set("Authorization", "Bot "+token)
	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		return result, errors.New("discord: bot verification unavailable")
	}
	var me struct {
		ID  snowflake.ID `json:"id"`
		Bot bool         `json:"bot"`
	}
	err = json.NewDecoder(io.LimitReader(response.Body, 16384)).Decode(&me)
	response.Body.Close()
	if err != nil || response.StatusCode != 200 || me.ID == 0 || !me.Bot {
		return result, errors.New("discord: a verified bot token is required")
	}
	d := newDriver(me.ID, token, restURL, gatewayURL, nil)
	if err := d.CheckIdentity(ctx); err != nil {
		return result, errors.New("discord: bot identity refused")
	}
	var target layoutChannel
	if err := d.client.Do(rest.GetChannel.Compile(nil, ch), nil, &target, rest.WithCtx(ctx)); err != nil || target.ID != ch || target.Type != 0 || target.GuildID == 0 || target.Flags&flagObfuscated != 0 {
		return result, errors.New("discord: choose an accessible server text channel")
	}
	account, err := desktopGateway(ctx, token, gatewayURL, me.ID.String(), channel, target.GuildID.String(), challenge, ready)
	if err != nil {
		return result, err
	}
	return DesktopProof{Account: account, Bot: me.ID.String(), Channel: channel}, nil
}

// The short-lived verifier owns one reader and one serial writer/heartbeat
// loop. Cancellation closes its exact socket and joins the reader. It neither
// resumes nor reconnects an uncertain proof and does not use the long-lived
// driver's dependency-owned heartbeat goroutine.
// Protocol: https://docs.discord.com/developers/events/gateway
func desktopGateway(parent context.Context, token, address, bot, channel, guild, challenge string, ready func(string)) (DesktopAccount, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	u, err := url.Parse(address)
	if err != nil {
		return DesktopAccount{}, errors.New("discord: gateway unavailable")
	}
	query := u.Query()
	query.Set("v", fmt.Sprint(gateway.Version))
	query.Set("encoding", "json")
	u.RawQuery = query.Encode()
	dialer := websocket.Dialer{HandshakeTimeout: 20 * time.Second}
	conn, _, err := dialer.DialContext(ctx, u.String(), nil)
	if err != nil {
		return DesktopAccount{}, errors.New("discord: gateway unavailable")
	}
	conn.SetReadLimit(512 << 10)
	type frame struct {
		Op       int             `json:"op"`
		Type     string          `json:"t"`
		Sequence *int            `json:"s"`
		Data     json.RawMessage `json:"d"`
	}
	frames := make(chan frame)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer close(frames)
		for {
			var value frame
			if conn.ReadJSON(&value) != nil {
				return
			}
			select {
			case frames <- value:
			case <-ctx.Done():
				return
			}
		}
	}()
	defer func() { cancel(); conn.Close(); <-readDone }()
	write := func(op int, data any) error {
		encoded, err := json.Marshal(map[string]any{"op": op, "d": data})
		if err != nil || len(encoded) > 4096 {
			return errors.New("discord: bounded gateway payload required")
		}
		conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return conn.WriteMessage(websocket.TextMessage, encoded)
	}
	var tick <-chan time.Time
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	var interval time.Duration
	var sequence *int
	hello, authenticated, awaitingAck := false, false, false
	heartbeat := func(requested bool) error {
		if awaitingAck && !requested {
			return errors.New("discord: gateway heartbeat unacknowledged")
		}
		if err := write(1, sequence); err != nil {
			return err
		}
		awaitingAck = true
		return nil
	}
	fail := func() (DesktopAccount, error) {
		return DesktopAccount{}, errors.New("discord: verification cancelled, expired or disconnected")
	}
	for {
		select {
		case <-ctx.Done():
			return fail()
		case <-tick:
			if heartbeat(false) != nil {
				return fail()
			}
			timer.Reset(interval)
		case message, ok := <-frames:
			if !ok || ctx.Err() != nil {
				return fail()
			}
			if message.Sequence != nil {
				sequence = message.Sequence
			}
			switch message.Op {
			case 10:
				if hello {
					return fail()
				}
				hello = true
				var value struct {
					Interval int `json:"heartbeat_interval"`
				}
				if json.Unmarshal(message.Data, &value) != nil || value.Interval < 100 || value.Interval > 300000 {
					return fail()
				}
				interval = time.Duration(value.Interval) * time.Millisecond
				jitter, err := rand.Int(rand.Reader, big.NewInt(int64(interval)))
				if err != nil {
					return fail()
				}
				timer = time.NewTimer(time.Duration(jitter.Int64()))
				tick = timer.C
				if write(2, map[string]any{"token": token, "intents": Intents, "properties": map[string]string{"os": runtime.GOOS, "browser": "hataori", "device": "hataori"}}) != nil {
					return fail()
				}
			case 11:
				awaitingAck = false
			case 1:
				if !hello || heartbeat(true) != nil {
					return fail()
				}
			case 7, 9:
				return fail()
			case 0:
				if !hello {
					return fail()
				}
				if message.Type == "READY" {
					if authenticated {
						return fail()
					}
					var value struct {
						User struct {
							ID string `json:"id"`
						} `json:"user"`
					}
					if json.Unmarshal(message.Data, &value) != nil || value.User.ID != bot {
						return fail()
					}
					authenticated = true
					ready(bot)
				} else if authenticated && message.Type == "MESSAGE_CREATE" {
					if account, ok := desktopAccount(bytes.NewReader(message.Data), channel, guild, challenge); ok && ctx.Err() == nil {
						return account, nil
					}
				}
			}
		}
	}
}

func desktopAccount(input io.Reader, channel, guild, challenge string) (DesktopAccount, bool) {
	var m struct {
		Channel string `json:"channel_id"`
		Guild   string `json:"guild_id"`
		Content string `json:"content"`
		Webhook string `json:"webhook_id"`
		Type    int    `json:"type"`
		Author  struct {
			ID       snowflake.ID `json:"id"`
			Username string       `json:"username"`
			Bot      bool         `json:"bot"`
			System   bool         `json:"system"`
		} `json:"author"`
	}
	if json.NewDecoder(io.LimitReader(input, 64<<10)).Decode(&m) != nil || m.Channel != channel || m.Guild != guild || m.Content != challenge || m.Webhook != "" || m.Type != 0 || m.Author.Bot || m.Author.System || m.Author.ID == 0 || m.Author.Username == "" || len(m.Author.Username) > 128 {
		return DesktopAccount{}, false
	}
	return DesktopAccount{ID: m.Author.ID.String(), Name: m.Author.Username}, true
}
