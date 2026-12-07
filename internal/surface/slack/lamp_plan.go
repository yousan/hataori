package slack

import (
	"fmt"

	"github.com/yousan/hataori/internal/surface"
)

// lampObservation is normalized by the caller, not decoded from a service
// response here. Owned means the reaction belongs to hataori itself. Statuses
// other than the four lamps represent unrelated reactions and are ignored.
type lampObservation struct {
	Message surface.MessageRef
	Status  surface.Status
	Owned   bool
}

// lampIntent requests an own-reaction change, never removal of other users'
// reactions. It is not evidence that a write was attempted or accepted.
type lampIntent struct {
	Message surface.MessageRef
	Status  surface.Status
	Add     bool
}

// planLamps computes changes from the supplied observation alone. Callers must
// observe again after failed or partial application; this function caches no
// success. Observations must come from the same adapter account as the target.
// An absent desired lamp is added before stale lamps are removed, preserving
// the existing status until the replacement is accepted.
func planLamps(message surface.MessageRef, desired surface.Status, observed []lampObservation) ([]lampIntent, error) {
	if message.Conv.Channel == "" || message.ID == "" {
		return nil, fmt.Errorf("slack: lamp target requires a channel and message")
	}
	if desired < surface.NoStatus || desired > surface.Failed {
		return nil, fmt.Errorf("slack: no lamp for status %d", desired)
	}
	has := make(map[surface.Status]bool)
	for _, observation := range observed {
		if observation.Message == message && observation.Owned {
			has[observation.Status] = true
		}
	}
	var plan []lampIntent
	if desired != surface.NoStatus && !has[desired] {
		plan = append(plan, lampIntent{Message: message, Status: desired, Add: true})
	}
	for _, status := range []surface.Status{surface.Working, surface.Waiting, surface.Done, surface.Failed} {
		if status != desired && has[status] {
			plan = append(plan, lampIntent{Message: message, Status: status})
		}
	}
	return plan, nil
}
