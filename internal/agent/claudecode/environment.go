package claudecode

import "fmt"

// CheckRepositoryVariable keeps repository launches on the login identity
// that the relay and probes use. These settings belong to the daemon.
func (a *Adapter) CheckRepositoryVariable(name string) error {
	switch name {
	case "HOME", "XDG_CONFIG_HOME", "CLAUDE_CONFIG_DIR":
		return fmt.Errorf("%s controls the agent's login configuration; set it in the daemon environment instead", name)
	case "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN",
		"CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR", "CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR",
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY":
		// Subscription admission probes the daemon's login kind; a
		// repository must not launch sessions billed another way.
		return fmt.Errorf("%s selects the agent's credentials or provider; set it in the daemon environment instead", name)
	}
	return nil
}
