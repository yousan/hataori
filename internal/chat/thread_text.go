package chat

// threadText renders the thread catalog's entry id with params in the
// language of scope's threads (ScopeLanguage), from the catalog that
// loadThreadText reads. The values are inserted as they are, never
// translated or read as a template. A language that does not resolve,
// which the config's check refuses, falls back to English.
func (f *FrontEnd) threadText(scope, id string, params map[string]string) string {
	language, err := f.ScopeLanguage(scope)
	if err != nil {
		language = "en"
	}
	c, err := loadThreadText()
	if err == nil {
		var text string
		if text, err = c.Render(id, language, params); err == nil {
			return text
		}
	}
	// The embedded catalog and every caller's parameters are checked by
	// tests; this is not reached.
	f.Log.Error("chat: a thread text could not be rendered", "id", id, "err", err)
	return ""
}
