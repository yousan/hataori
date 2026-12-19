package agent

// ConfinedModelChooser is an adapter whose confined launch accepts only some
// models and efforts. It does no I/O.
type ConfinedModelChooser interface {
	// ConfinedModel returns model and effort unchanged when a confined
	// launch accepts them, and otherwise a model it accepts with an effort
	// that model supports.
	ConfinedModel(model, effort string) (string, string)
}

// ConfinedModel is the model and effort a confined launch of a, whose model
// is not the user's choice (as a report summary), is given: a's choice, or
// model and effort unchanged when a does not choose.
func ConfinedModel(a Adapter, model, effort string) (string, string) {
	if c, ok := a.(ConfinedModelChooser); ok {
		return c.ConfinedModel(model, effort)
	}
	return model, effort
}
