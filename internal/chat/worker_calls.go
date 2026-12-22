package chat

import "github.com/yousan/hataori/internal/surface"

// workerCallOrder turns a channel call into an ordinary order before the
// order's validation, authorization and durable receipt. Persist the expanded
// order so a redelivery keeps its original repository even after config changes.
func (f *FrontEnd) workerCallOrder(in surface.Inbound, text string) string {
	sc, ok := f.Scopes[in.Ref.Conv.Channel]
	if !ok || in.Ref.Conv.Thread != "" || !in.Call || in.RejectedCall || in.Author.Kind != surface.Person ||
		!(sc.Calls == "worker" || sc.Calls == "" && sc.Repo != "") {
		return text
	}
	if _, explicit := parseTrigger(f.Trigger, text); explicit {
		return text
	}
	expanded := f.Trigger + " " + text
	o, _ := parseTrigger(f.Trigger, expanded)
	if o.Repo == "" && sc.Repo != "" {
		expanded = f.Trigger + " repo:" + sc.Repo + " " + text
	}
	return expanded
}
