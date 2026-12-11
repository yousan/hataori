package chat

import (
	"embed"
	"errors"
	"io/fs"
	"strings"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
)

//go:embed textcatalog/data/dashboard.json
var accessExplanationFiles embed.FS

var loadAccessExplanationText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(accessExplanationFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// accessExplanationBase names the main sentence of a dashboard access
// request's explanation, as the backend already selected it. The formatter
// only composes words: it never grants access, chooses a route, checks a
// listener, sends a notice or issues a link, and it reads no control state.
type accessExplanationBase string

const (
	accessExplanationQueueFull            accessExplanationBase = "queue_full"
	accessExplanationRecorded             accessExplanationBase = "recorded"
	accessExplanationSuperseded           accessExplanationBase = "superseded"
	accessExplanationAuthorizationChanged accessExplanationBase = "authorization_changed"
	accessExplanationConfigurationChanged accessExplanationBase = "configuration_changed"
	accessExplanationIntentChanged        accessExplanationBase = "intent_changed"
	accessExplanationApproved             accessExplanationBase = "approved"
	// accessExplanationTerminal takes the request's decision as opaque text.
	accessExplanationTerminal accessExplanationBase = "terminal"
	accessExplanationDurable  accessExplanationBase = "durable"
)

var accessExplanationBaseIDs = map[accessExplanationBase]string{
	accessExplanationQueueFull:            "dashboard.access.queue_full",
	accessExplanationRecorded:             "dashboard.access.recorded",
	accessExplanationSuperseded:           "dashboard.access.superseded",
	accessExplanationAuthorizationChanged: "dashboard.access.authorization_changed",
	accessExplanationConfigurationChanged: "dashboard.access.configuration_changed",
	accessExplanationIntentChanged:        "dashboard.access.intent_changed",
	accessExplanationApproved:             "dashboard.access.approved",
	accessExplanationTerminal:             "dashboard.access.terminal",
	accessExplanationDurable:              "dashboard.decision.durable",
}

// accessExplanationSuffix names a sentence appended after the base. Each
// catalog entry carries its own leading space in both languages.
type accessExplanationSuffix string

const (
	accessExplanationListenerNotReady accessExplanationSuffix = "listener_not_ready"
	accessExplanationDeferred         accessExplanationSuffix = "deferred"
	accessExplanationDeliveryUnknown  accessExplanationSuffix = "delivery_unknown"
	accessExplanationRetryExhausted   accessExplanationSuffix = "retry_exhausted"
)

var accessExplanationSuffixIDs = map[accessExplanationSuffix]string{
	accessExplanationListenerNotReady: "dashboard.access.listener_not_ready",
	accessExplanationDeferred:         "dashboard.access.deferred",
	accessExplanationDeliveryUnknown:  "dashboard.access.delivery_unknown",
	accessExplanationRetryExhausted:   "dashboard.access.retry_exhausted",
}

// accessExplanation is an explanation the caller has already selected:
// one base, the opaque decision text when the base is
// accessExplanationTerminal, and suffixes in the order they are shown.
//
// Mapping a backend status to these values, and stable backend message
// identifiers to replace the English message, are not implemented here.
type accessExplanation struct {
	Base     accessExplanationBase
	Decision string
	Suffixes []accessExplanationSuffix
}

var (
	errAccessExplanationLanguage = errors.New("dashboard access explanation: language must be en or ja")
	errAccessExplanationBase     = errors.New("dashboard access explanation: unknown base")
	errAccessExplanationSuffix   = errors.New("dashboard access explanation: unknown or repeated suffix")
	errAccessExplanationDecision = errors.New("dashboard access explanation: decision text belongs to the terminal base only and is required there")
)

// renderAccessExplanation composes x in language, en or ja. Anything it
// does not know fails with an error and no text; there is no fallback.
func renderAccessExplanation(language string, x accessExplanation) (string, error) {
	if language != "en" && language != "ja" {
		return "", errAccessExplanationLanguage
	}
	id, ok := accessExplanationBaseIDs[x.Base]
	if !ok {
		return "", errAccessExplanationBase
	}
	params := map[string]string{}
	if x.Base == accessExplanationTerminal {
		if x.Decision == "" {
			return "", errAccessExplanationDecision
		}
		params["decision"] = x.Decision
	} else if x.Decision != "" {
		return "", errAccessExplanationDecision
	}
	suffixIDs := make([]string, 0, len(x.Suffixes))
	seen := map[accessExplanationSuffix]bool{}
	for _, s := range x.Suffixes {
		sid, ok := accessExplanationSuffixIDs[s]
		if !ok || seen[s] {
			return "", errAccessExplanationSuffix
		}
		seen[s] = true
		suffixIDs = append(suffixIDs, sid)
	}
	catalog, err := loadAccessExplanationText()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	base, err := catalog.Render(id, language, params)
	if err != nil {
		return "", err
	}
	b.WriteString(base)
	for _, sid := range suffixIDs {
		line, err := catalog.Render(sid, language, map[string]string{})
		if err != nil {
			return "", err
		}
		b.WriteString(line)
	}
	return b.String(), nil
}
