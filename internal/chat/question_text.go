package chat

import (
	"embed"
	"io/fs"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
)

//go:embed textcatalog/data/question.json
var questionTextFiles embed.FS

var loadQuestionText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(questionTextFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// questionText renders the question catalog's entry id in the language of
// scope (ScopeLanguage), with the parameters values inserted once, as
// they are. english is the entry's English words, the line when the
// language or the embedded catalog cannot be read; the question family's
// source inventory points at them.
func (f *FrontEnd) questionText(scope, id, english string, values map[string]string) string {
	language, err := f.ScopeLanguage(scope)
	if err != nil {
		return english
	}
	catalog, err := loadQuestionText()
	if err != nil {
		return english
	}
	text, err := catalog.Render(id, language, values)
	if err != nil {
		return english
	}
	return text
}

// questionEnd is the line under a question of scope that ended: answered
// with answer, or withdrawn. It is in the language of scope
// (ScopeLanguage). The answer is inserted once, as it is. The line is a
// decoration, so it falls back to its English words, the catalog's English
// that the tests pin, when the language or the embedded catalog cannot be
// read.
func (f *FrontEnd) questionEnd(scope string, answered bool, answer string) string {
	id, english, values := "question.withdrawn", "(No longer waiting for an answer.)", map[string]string{}
	if answered {
		id, english, values = "question.answered", "Answered: "+answer, map[string]string{"answer": answer}
	}
	language, err := f.ScopeLanguage(scope)
	if err != nil {
		return english
	}
	catalog, err := loadQuestionText()
	if err != nil {
		return english
	}
	text, err := catalog.Render(id, language, values)
	if err != nil {
		return english
	}
	return text
}
