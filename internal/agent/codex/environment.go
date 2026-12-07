package codex

import (
	"fmt"
	"slices"
	"strings"
)

// Variables that select the credential, provider or API endpoint Codex uses.
// Subscription admission probes the daemon's environment only, so a
// repository may not set any of them, with any value: an empty one turns a
// daemon setting off. Whole families are refused by prefix. A name that the
// daemon's own Codex configuration reads through a provider's env_key or
// env_http_headers is not known here; docs/configuration.md says so.
var (
	loginNames = []string{
		"CODEX_API_KEY", "CODEX_ACCESS_TOKEN", "CODEX_CA_CERTIFICATE",
		// Cloud credentials and project selection of the built-in providers.
		"GOOGLE_APPLICATION_CREDENTIALS", "GOOGLE_CLOUD_PROJECT", "GOOGLE_CLOUD_LOCATION",
		"GCLOUD_PROJECT", "CLOUDSDK_CONFIG",
		// Which server is trusted as the endpoint.
		"SSL_CERT_FILE", "SSL_CERT_DIR",
	}
	loginPrefixes = []string{"OPENAI_", "AWS_", "AZURE_"}
)

// CheckRepositoryVariable keeps repository launches on the login identity
// that the relay and probes use. These settings belong to the daemon.
func (a *Adapter) CheckRepositoryVariable(name string) error {
	switch name {
	case "HOME", "XDG_CONFIG_HOME", "CODEX_HOME":
		return fmt.Errorf("%s controls the agent's login configuration; set it in the daemon environment instead", name)
	}
	if slices.Contains(loginNames, name) || slices.ContainsFunc(loginPrefixes, func(p string) bool { return strings.HasPrefix(name, p) }) {
		return fmt.Errorf("%s selects the agent's credentials, provider or endpoint; set it in the daemon environment instead", name)
	}
	return nil
}
