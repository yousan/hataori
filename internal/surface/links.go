package surface

// Link is navigation chosen by the recipient, not a callback to the agent.
// A driver renders it as a button when supported, or a complete text link.
type Link struct {
	Label, URL string
	Plain      bool // render as a secondary text link instead of a navigation button
}
