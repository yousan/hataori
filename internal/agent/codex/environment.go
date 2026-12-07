package codex

import "fmt"

// CheckRepositoryVariable keeps repository launches on the login identity
// that the relay and probes use. These settings belong to the daemon.
func (a *Adapter) CheckRepositoryVariable(name string) error {
	switch name {
	case "HOME", "XDG_CONFIG_HOME", "CODEX_HOME":
		return fmt.Errorf("%s controls the agent's login configuration; set it in the daemon environment instead", name)
	case "OPENAI_API_KEY", "CODEX_API_KEY":
		// Subscription admission probes the daemon's login kind; a
		// repository must not launch sessions billed another way.
		return fmt.Errorf("%s selects the agent's credentials; set it in the daemon environment instead", name)
	}
	return nil
}
