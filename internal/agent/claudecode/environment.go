package claudecode

import "fmt"

// CheckRepositoryVariable keeps repository launches on the login identity
// that the relay and probes use. These settings belong to the daemon.
func (a *Adapter) CheckRepositoryVariable(name string) error {
	switch name {
	case "HOME", "XDG_CONFIG_HOME", "CLAUDE_CONFIG_DIR":
		return fmt.Errorf("%s controls the agent's login configuration; set it in the daemon environment instead", name)
	}
	return nil
}
