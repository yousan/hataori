package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/desktopsetup"
	"github.com/yousan/hataori/internal/desktopstate"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/surface/discord"
)

type desktopDiscordInput struct {
	Action    string `json:"action"`
	Token     string `json:"token,omitempty"`
	Channel   string `json:"channel,omitempty"`
	Challenge string `json:"challenge,omitempty"`
	Account   string `json:"account,omitempty"`
}

type desktopVerify func(context.Context, string, string, string, func(string)) (discord.DesktopProof, error)

func desktopRecognized(root string) error {
	owned, err := desktopsetup.IsLocalRoot(root)
	if err == nil && !owned {
		owned, err = desktopstate.RecognizesRoot(root)
	}
	if err != nil || !owned {
		return errors.New("desktop: recognized private instance required")
	}
	return nil
}

func desktopDiscordConfig(s *desktopstate.State) (*instance.Config, string, error) {
	data, err := s.ConfigSnapshot()
	if err != nil {
		return nil, "", err
	}
	cfg, err := instance.ParseConfig(data)
	if err != nil {
		return nil, "", err
	}
	if _, found := cfg.Drivers[discord.Name]; found {
		return nil, "", errors.New("desktop: existing Discord configuration retained")
	}
	return cfg, desktopstate.Digest(data), nil
}

func desktopDiscordInfo(ctx context.Context, root string, out io.Writer) error {
	if err := desktopRecognized(root); err != nil {
		return err
	}
	s, err := desktopstate.Open(ctx, root)
	if err != nil {
		return err
	}
	defer s.Close()
	record, err := s.Integration(ctx, discord.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return json.NewEncoder(out).Encode(map[string]any{"status": "idle"})
	}
	if err != nil {
		return err
	}
	cfg, binding, err := desktopDiscordConfig(s)
	if err != nil || binding != record.ConfigSHA || cfg.Owner != record.Owner || s.CheckIntegration(record) != nil {
		return errors.New("desktop: existing integration binding refused")
	}
	if _, err := cfg.People.WithOwnerID(discord.Name + ":" + record.Account); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(map[string]any{"status": "saved", "account": discord.DesktopAccount{ID: record.Account, Name: record.Name}})
}

func desktopDiscordMain(parent context.Context, root string, in io.ReadCloser, out io.Writer, verify desktopVerify) error {
	if err := desktopRecognized(root); err != nil {
		return err
	}
	s, err := desktopstate.Open(parent, root)
	if err != nil {
		return err
	}
	defer s.Close()
	cfg, binding, err := desktopDiscordConfig(s)
	if err != nil {
		return err
	}
	if _, err := s.Integration(parent, discord.Name); !errors.Is(err, sql.ErrNoRows) {
		return errors.New("desktop: existing integration retained")
	}
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), 16<<10)
	decode := func(line []byte) (desktopDiscordInput, error) {
		var v desktopDiscordInput
		d := json.NewDecoder(bytes.NewReader(line))
		d.DisallowUnknownFields()
		if d.Decode(&v) != nil {
			return v, errors.New("desktop: invalid connection request")
		}
		var extra any
		if d.Decode(&extra) != io.EOF {
			return v, errors.New("desktop: invalid connection request")
		}
		return v, nil
	}
	if !scanner.Scan() {
		return errors.New("desktop: connection input required")
	}
	initial, err := decode(scanner.Bytes())
	if err != nil || initial.Action != "begin" || initial.Challenge != "" || initial.Account != "" || len(initial.Token) == 0 || len(initial.Token) > 4096 || !desktopValidID(initial.Channel) {
		return errors.New("desktop: invalid connection request")
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()
	expires, _ := ctx.Deadline()
	nonce := desktopstate.NewLocalKey()
	challenge := "!hataori-connect " + nonce
	var mu sync.Mutex
	emit := func(v any) error { mu.Lock(); defer mu.Unlock(); return json.NewEncoder(out).Encode(v) }
	proofDone := make(chan struct{})
	var proof discord.DesktopProof
	var proofErr error
	go func() {
		defer close(proofDone)
		proof, proofErr = verify(ctx, initial.Token, initial.Channel, challenge, func(bot string) {
			if emit(map[string]any{"event": "challenge", "nonce": nonce, "challenge": challenge, "bot": bot, "expires": expires.UnixMilli()}) != nil {
				cancel()
			}
		})
	}()
	defer func() { cancel(); <-proofDone }() // cancel AND join the live gateway
	lines := make(chan []byte)
	go func() {
		defer close(lines)
		for scanner.Scan() {
			line := bytes.Clone(scanner.Bytes())
			select {
			case lines <- line:
			case <-ctx.Done():
				return
			}
		}
	}()
	// Do not join the reader. Closing a blocking descriptor (the pipe or
	// socket a parent such as Node gives as stdin) does not interrupt a
	// read already waiting on it, so joining would keep the helper alive
	// until the parent closes its end. Once ctx is cancelled the reader
	// forwards nothing more, and the process exits when this returns.
	defer func() { cancel(); in.Close() }()
	proofReady := proofDone
	verified := false
	for {
		select {
		case <-ctx.Done():
			return errors.New("desktop: connection cancelled or expired")
		case <-proofReady:
			proofReady = nil
			if proofErr != nil || ctx.Err() != nil || !desktopValidID(proof.Account.ID) || !desktopValidID(proof.Bot) || proof.Channel != initial.Channel || proof.Account.Name == "" || len(proof.Account.Name) > 128 {
				return errors.New("desktop: account verification refused")
			}
			if _, err := cfg.People.WithOwnerID(discord.Name + ":" + proof.Account.ID); err != nil {
				return errors.New("desktop: existing owner association retained")
			}
			verified = true
			if err := emit(map[string]any{"event": "verified", "nonce": nonce, "account": proof.Account}); err != nil {
				return err
			}
		case line, ok := <-lines:
			if !ok {
				return nil
			} // closing the owned stdin is cancellation, not confirmation
			request, err := decode(line)
			if err != nil || request.Token != "" || request.Channel != "" {
				return errors.New("desktop: invalid connection action")
			}
			if request.Action == "cancel" {
				return nil
			}
			if request.Action != "confirm" || !verified || request.Challenge != nonce || request.Account != proof.Account.ID || ctx.Err() != nil {
				return errors.New("desktop: unverified, expired or replayed confirmation refused")
			}
			current, currentBinding, err := desktopDiscordConfig(s)
			if err != nil || currentBinding != binding || current.Owner != cfg.Owner {
				return errors.New("desktop: existing owner/configuration changed")
			}
			if _, err := current.People.WithOwnerID(discord.Name + ":" + proof.Account.ID); err != nil {
				return err
			}
			record := desktopstate.Integration{Client: discord.Name, Key: nonce, ConfigSHA: binding, Owner: cfg.Owner, Account: proof.Account.ID, Name: proof.Account.Name, Bot: proof.Bot, Channel: proof.Channel}
			if err := s.CommitIntegration(ctx, record, initial.Token); err != nil {
				return errors.New("desktop: private connection save refused; prior state retained")
			}
			return emit(map[string]any{"event": "saved", "nonce": nonce, "account": proof.Account})
		}
	}
}

// desktopLoadDiscord applies only a confirmed, exact-config-bound association.
// Base configuration/owner are immutable; there is no first-arrival ownership.
func desktopLoadDiscord(ctx context.Context, root string, cfg *instance.Config) error {
	s, err := desktopstate.Open(ctx, root)
	if err != nil {
		return err
	}
	defer s.Close()
	record, err := s.Integration(ctx, discord.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if cfg.Owner != record.Owner || s.CheckIntegration(record) != nil {
		return errors.New("desktop: integration owner/configuration binding refused")
	}
	if _, found := cfg.Drivers[discord.Name]; found {
		return errors.New("desktop: existing Discord driver retained")
	}
	next, err := cfg.People.WithOwnerID(discord.Name + ":" + record.Account)
	if err != nil {
		return err
	}
	for _, scope := range cfg.Scopes {
		if scope.Key == record.Channel {
			return errors.New("desktop: existing channel scope retained")
		}
	}
	settings, err := json.Marshal(discord.Settings{BotID: record.Bot, TokenFile: record.TokenFile})
	if err != nil {
		return err
	}
	if cfg.Drivers == nil {
		cfg.Drivers = map[string][]byte{}
	}
	cfg.Drivers[discord.Name] = settings
	cfg.People = next
	cfg.Scopes = append(cfg.Scopes, instance.Scope{Key: record.Channel, Client: discord.Name, FromApp: true, Enabled: true, Agent: cfg.Agent, Machines: []string{instance.LocalMachine}})
	return nil
}
