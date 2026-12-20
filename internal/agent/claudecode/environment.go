package claudecode

import (
	"fmt"
	"slices"
	"strings"
)

// Variables that select the credential, provider or API endpoint Claude Code
// uses. Subscription admission probes the daemon's environment only, so a
// repository may not set any of them, with any value: an empty one turns a
// daemon setting off. Whole families are refused by prefix so that a new
// provider switch, credential or endpoint of a known family is covered too.
//
// A credential helper in the settings (apiKeyHelper, the AWS and Google Cloud
// credential helpers) runs with the session's environment and may read any
// variable, whether the daemon passes it or not, and hataori does not read
// those settings. So no variable can be shown to leave the credential alone,
// and the check fails closed: Claude Code refuses every repository variable.
// The checks before the last one only give a more specific reason.
var (
	loginNames = []string{
		"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL",
		"ANTHROPIC_CUSTOM_HEADERS", "ANTHROPIC_PROFILE",
		"ANTHROPIC_FEDERATION_RULE_ID", "ANTHROPIC_ORGANIZATION_ID", "ANTHROPIC_WORKSPACE_ID",
		"ANTHROPIC_SMALL_FAST_MODEL_AWS_REGION",
		"CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST",
		// Cloud credentials and project selection read by the provider SDKs.
		"GOOGLE_APPLICATION_CREDENTIALS", "GOOGLE_CLOUD_PROJECT", "GCLOUD_PROJECT",
		"CLOUDSDK_CONFIG", "CLOUD_ML_REGION",
		// Which server is trusted as the endpoint.
		"NODE_EXTRA_CA_CERTS", "NODE_TLS_REJECT_UNAUTHORIZED", "CLAUDE_CODE_CERT_STORE",
		"SSL_CERT_FILE", "SSL_CERT_DIR",
	}
	loginPrefixes = []string{
		"ANTHROPIC_BEDROCK_", "ANTHROPIC_VERTEX_", "ANTHROPIC_FOUNDRY_",
		"ANTHROPIC_AWS_", "ANTHROPIC_GOOGLE_CLOUD_",
		"CLAUDE_CODE_USE_", "CLAUDE_CODE_SKIP_",
		"CLAUDE_CODE_OAUTH_", "CLAUDE_CODE_API_KEY_", "CLAUDE_CODE_CLIENT_",
		"VERTEX_REGION_", "AWS_", "AZURE_",
	}
)

// CheckRepositoryVariable keeps repository launches on the login identity
// that the relay and probes use. These settings belong to the daemon.
func (a *Adapter) CheckRepositoryVariable(name string) error {
	switch name {
	case "HOME", "XDG_CONFIG_HOME", "CLAUDE_CONFIG_DIR":
		return fmt.Errorf("%s controls the agent's login configuration; set it in the daemon environment instead", name)
	}
	if slices.Contains(loginNames, name) || slices.ContainsFunc(loginPrefixes, func(p string) bool { return strings.HasPrefix(name, p) }) {
		return fmt.Errorf("%s selects the agent's credentials, provider or endpoint; set it in the daemon environment instead", name)
	}
	if slices.Contains(a.passEnv, name) {
		return fmt.Errorf("%s is passed from the daemon environment (pass_env), where a credential helper may read it; a repository cannot replace it", name)
	}
	return fmt.Errorf("%s: a credential helper in Claude Code's settings (apiKeyHelper, the AWS and Google Cloud credential helpers) may read any variable, set or not, which hataori cannot check, so Claude Code takes no repository environment", name)
}
