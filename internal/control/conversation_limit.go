package control

import (
	"context"
	"errors"
)

// ConversationLimits is an optional in-process owner-dashboard capability.
// It changes no socket message or operation grant.
type ConversationLimits interface {
	ConversationLimit(context.Context, string) (ConversationLimit, error)
	SetConversationLimit(context.Context, string, string, int, int) (ConversationLimit, error)
}

var ErrLimitConflict = errors.New("conversation limit changed")
var ErrLimitInvalid = errors.New("invalid conversation limit or confirmation")

// ConversationLimit describes the configured cap separately from observed usage.
type ConversationLimit struct {
	Scope      string `json:"scope"`
	Configured int    `json:"configured"`
	Limit      int    `json:"limit"`
	Version    string `json:"version"`
}
