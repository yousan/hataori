package control

import (
	"context"
	"errors"
)

var (
	ErrSettingConflict = errors.New("the setting changed; read it again")
	ErrSettingInvalid  = errors.New("invalid setting")
)

// ChannelNameSettings is an optional in-process capability of an owner-bound
// dashboard API. It is not a new control-socket message or chat-service rename.
type ChannelNameSettings interface {
	ChannelName(context.Context, string) (ChannelName, error)
	SetChannelName(context.Context, string, string, string) (ChannelName, error)
}

// ChannelNameProjection optionally supplies owner-only dashboard list labels.
// The implementation checks the caller's authority on every read. Ineligible
// callers receive an empty name without attempting a refused setting operation.
// Implementing this in-process interface is not itself an authorization grant.
type ChannelNameProjection interface {
	ChannelDisplayName(context.Context, string) (string, error)
}

// ChannelName reports the committed override and the configured fallback.
// Empty Name clears the override. Version is a non-bearer concurrency token.
type ChannelName struct {
	Scope      string `json:"scope"`
	Name       string `json:"name"`
	Configured string `json:"configured"`
	Version    string `json:"version"`
}
