package agent

// BackgroundReporter is implemented by an adapter whose agent starts a turn
// of its own to report each background task that ended. For such an agent
// the end of a task is not the end of its work: the result reaches the chat
// only in that later turn. The background tasks of its last turn therefore
// count as that turn's end event gave them, and a subagent's end reported
// since does not lower the count; the next turn's end does.
type BackgroundReporter interface {
	ReportsBackgroundEnds() bool
}

// ReportsBackgroundEnds reports whether a's agent starts a turn of its own to
// report each background task that ended. An adapter that does not say so,
// or none, does not.
func ReportsBackgroundEnds(a Adapter) bool {
	b, ok := a.(BackgroundReporter)
	return ok && b.ReportsBackgroundEnds()
}
