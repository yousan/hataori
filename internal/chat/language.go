package chat

import "github.com/yousan/hataori/internal/chat/textcatalog"

// MessageLanguage selects the catalog language for a message. recipient is a
// configured person name for a private message, or empty for shared messages.
// Callers resolve authenticated identities separately; this grants no access
// and reads no service locale, conversation, login or dashboard state.
func (f *FrontEnd) MessageLanguage(recipient string) (string, error) {
	return textcatalog.ResolveLanguage(f.Language, f.People.Language(recipient))
}

// ScopeLanguage selects the catalog language for a message shared in the
// threads of scope, of any client: the scope's language when set, else the
// instance's, else en. A scope of another client is found in Languages, as
// a link here may show its threads. A private message to a person follows
// MessageLanguage instead, never the scope.
func (f *FrontEnd) ScopeLanguage(scope string) (string, error) {
	language := f.Languages[scope]
	if sc, own := f.Scopes[scope]; own {
		language = sc.Language
	}
	return textcatalog.ResolveLanguage(f.Language, language)
}
