package chat

// scopeLine is the thread catalog's entry id, one without parameters, in
// the language of scope (threadText). english is its English words, which
// the tests pin to the entry: it is the line when the entry cannot be
// rendered, which threadText logs and those tests rule out.
func (f *FrontEnd) scopeLine(scope, id, english string) string {
	if text := f.threadText(scope, id, nil); text != "" {
		return text
	}
	return english
}
