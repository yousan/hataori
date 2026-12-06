package discord

import "log/slog"

// The dependency logs raw request/response bodies, token-bearing REST
// endpoints (even at warning level) and gateway frames. Those diagnostics
// cannot reach an instance logger. The driver reports sanitized outcomes.
var libraryLog = slog.New(slog.DiscardHandler)
