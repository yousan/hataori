package chat

import "log/slog"

// callScanLimitUnsearched says, for each budget reason, what a call scan left
// unsearched. Only these reasons are reported; every other stop is not a limit.
var callScanLimitUnsearched = map[string]string{
	"thread_budget":  "the channel's older chat threads",
	"message_budget": "the older messages of the thread being read and the threads after it",
}

// logCallScanLimit writes one record when a call scan stopped at its thread or
// message budget. The record names only the client, the channel, the reason and
// what stayed unsearched: never a message body, author, message or thread ID,
// cursor or callback error. It writes nothing for any other status.
func logCallScanLimit(log *slog.Logger, client, channel string, status callTraversalStatus) {
	unsearched, ok := callScanLimitUnsearched[status.Reason]
	if !ok || log == nil {
		return
	}
	log.Warn("chat: catch-up: a call scan stopped at a limit; some history was not searched",
		"client", client, "channel", channel, "reason", status.Reason, "unsearched", unsearched)
}
