package codex

import (
	"fmt"
	"slices"
	"strings"
)

// Variables that select the credential, provider or API endpoint Codex uses.
// Subscription admission probes the daemon's environment only, so a
// repository may not set any of them, with any value: an empty one turns a
// daemon setting off. Whole families are refused by prefix.
//
// Codex's configuration can also bind any name to a provider's credential
// (env_key) or to a request header (env_http_headers), and hataori does not
// read that configuration. So no binding can be established, and the check
// fails closed: Codex refuses every repository variable. The checks before
// the last one only give a more specific reason.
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
	// Parts of a name that mark a credential anywhere in it, like Codex's
	// own default for what a subprocess must not inherit.
	credentialParts = []string{"KEY", "TOKEN", "SECRET", "PASSWORD", "PASSWD", "PASSPHRASE", "CREDENTIAL", "COOKIE"}
	// Words that mark a credential only as a whole word: AUTHOR is not one.
	credentialWords = []string{"AUTH", "AUTHORIZATION", "BEARER", "JWT"}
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
	if slices.Contains(a.passEnv, name) {
		return fmt.Errorf("%s is passed from the daemon environment (pass_env), where Codex's configuration may bind it to a credential or request header; a repository cannot replace it", name)
	}
	if credentialName(name) {
		return fmt.Errorf("%s looks like a credential, which Codex's configuration may bind to a provider; set it in the daemon environment and pass it with pass_env instead", name)
	}
	return fmt.Errorf("%s: Codex's configuration may bind any variable to a provider credential or request header (env_key, env_http_headers), which hataori cannot check, so Codex takes no repository environment", name)
}

func credentialName(name string) bool {
	upper := strings.ToUpper(name)
	if slices.ContainsFunc(credentialParts, func(p string) bool { return strings.Contains(upper, p) }) {
		return true
	}
	words := strings.FieldsFunc(upper, func(r rune) bool { return (r < 'A' || r > 'Z') && (r < '0' || r > '9') })
	return slices.ContainsFunc(words, func(w string) bool { return slices.Contains(credentialWords, w) })
}
