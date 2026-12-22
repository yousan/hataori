package claudecode

import "encoding/json"

// SharedLogin recognizes only billing modes captured from auth status.
// Missing, malformed, logged-out and unknown status is never a grant.
func SharedLogin(out []byte) bool {
	var s struct {
		LoggedIn    bool
		AuthMethod  string
		APIProvider string
	}
	if json.Unmarshal(out, &s) != nil || !s.LoggedIn {
		return false
	}
	switch s.APIProvider {
	case "firstParty":
		return s.AuthMethod == "api_key"
	case "bedrock", "vertex", "foundry":
		return s.AuthMethod == "third_party"
	default:
		return false
	}
}
