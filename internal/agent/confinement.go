package agent

import "errors"

// ConfinedChoices validates a model and effort against an adapter's configured
// confinement capabilities without consulting the host or the provider.
// Each actual launch must still attest every required confinement property.
type ConfinedChoices interface {
	CheckConfined(model, effort string) error
}

// CheckConfined refuses an adapter that does not declare confinement support.
func CheckConfined(a Adapter, model, effort string) error {
	c, ok := a.(ConfinedChoices)
	if !ok {
		return errors.New("the adapter does not declare support for confined launches")
	}
	return c.CheckConfined(model, effort)
}
