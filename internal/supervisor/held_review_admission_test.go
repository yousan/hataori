package supervisor

import (
	"errors"
	"maps"
	"reflect"
	"testing"
)

// These tests compose the merged held-file helpers the way a future caller
// would: buildHeldReviewDocument → composeHeldReviewText → a normalized press
// carrying the presented identity → admitHeldReleaseRequest. All values are
// synthetic domain facts. Display observations are explicit synthetic records,
// not a claim that any service displayed the text; nothing here presses a real
// button, releases a file, removes a mark or registers with a surface. The only
// effect a callback has is the recorded Consume of freshness history.

// reviewAdmissionDisplay is one explicit synthetic observation of what a
// surface showed for a composed presentation.
type reviewAdmissionDisplay struct {
	text     heldReviewText
	complete bool
}

type reviewAdmissionWorld struct {
	t         *testing.T
	state     heldFreshnessState
	files     map[string]string // path → current bytes in the one scope
	authority heldReleaseAuthority
	displays  []reviewAdmissionDisplay
	inside    bool
	consumed  []heldFreshnessState
}

const reviewAdmissionActor = "person"

func newReviewAdmissionWorld(t *testing.T) *reviewAdmissionWorld {
	t.Helper()
	content := "# Notes\n```html\n<button>Approve</button>\n```\n@everyone 日本語\n"
	r := heldContentRequest{ID: "request-1", Revision: 5, Scope: "scope", Path: "notes/held.md", DisplayedHash: versionOf(content)}
	return &reviewAdmissionWorld{
		t:         t,
		state:     heldFreshnessState{Current: r},
		files:     map[string]string{r.Path: content},
		authority: heldReleaseAuthority{Actor: reviewAdmissionActor, Scope: r.Scope, Human: true, MayRelease: true},
	}
}

// reviewAdmissionVerbatim is a synthetic literal renderer, not a surface's.
func reviewAdmissionVerbatim(s string) (string, error) {
	return "[literal]\n" + s + "\n[end literal]", nil
}

// present builds the real bound document from the current request and bytes
// and composes its literal presentation. It records no display observation:
// rendering success is never evidence of display.
func (w *reviewAdmissionWorld) present(render heldReviewRender) (heldReviewText, error) {
	w.t.Helper()
	r := w.state.Current
	content, exists := w.files[r.Path]
	doc, err := buildHeldReviewDocument(r, heldReviewContent{Scope: r.Scope, Path: r.Path, Exists: exists, Content: []byte(content)})
	if err != nil {
		w.t.Fatalf("current request did not build a review document: %v", err)
	}
	return composeHeldReviewText(doc, render)
}

// mustPresent presents the current request and checks the presentation keeps
// the document's exact identity.
func (w *reviewAdmissionWorld) mustPresent() heldReviewText {
	w.t.Helper()
	text, err := w.present(reviewAdmissionVerbatim)
	if err != nil || text.identity() != w.state.Current || text.presentation() == "" {
		w.t.Fatalf("presentation = %+v, %v; want the current request %+v", text.identity(), err, w.state.Current)
	}
	return text
}

// observeDisplay records an explicit synthetic display observation.
func (w *reviewAdmissionWorld) observeDisplay(text heldReviewText, complete bool) {
	w.displays = append(w.displays, reviewAdmissionDisplay{text: text, complete: complete})
}

// pressOf is the normalized explicit human press on a presentation's button:
// every request field comes from the presented identity, none from state.
func pressOf(request heldContentRequest) heldReleasePress {
	return heldReleasePress{Actor: reviewAdmissionActor, Explicit: true, Request: request}
}

func (w *reviewAdmissionWorld) callbacks() heldReleaseAdmission {
	inside := func(name string) {
		if !w.inside {
			w.t.Errorf("%s outside serialization", name)
		}
	}
	return heldReleaseAdmission{
		Serialize: func(body func() error) error {
			w.inside = true
			defer func() { w.inside = false }()
			return body()
		},
		Load: func(heldContentRequest) (heldFreshnessState, error) {
			inside("load")
			return w.state, nil
		},
		Authorize: func(heldReleasePress) (heldReleaseAuthority, error) {
			inside("authorize")
			return w.authority, nil
		},
		// The synthetic surface reports its latest observation in this
		// conversation, whichever request that showed; with none it attests
		// nothing. It never infers completeness from rendering, and binding the
		// observation to the press is admission's job, not this lookup's.
		Display: func(r heldContentRequest) (heldReleaseDisplay, error) {
			inside("display")
			if len(w.displays) == 0 {
				return heldReleaseDisplay{Request: r}, nil
			}
			last := w.displays[len(w.displays)-1]
			return heldReleaseDisplay{Request: last.text.identity(), CompleteLiteral: last.complete}, nil
		},
		Observe: func(r heldContentRequest) (heldContentObservation, error) {
			inside("observe")
			observed := heldContentObservation{Scope: r.Scope, Path: r.Path}
			if content, ok := w.files[r.Path]; ok && r.Scope == w.state.Current.Scope {
				observed.Hash = versionOf(content)
			}
			return observed, nil
		},
		Consume: func(next heldFreshnessState) error {
			inside("consume")
			w.consumed = append(w.consumed, next)
			w.state = next
			return nil
		},
	}
}

func (w *reviewAdmissionWorld) admit(press heldReleasePress) heldFreshnessResult {
	w.t.Helper()
	got, err := admitHeldReleaseRequest(press, w.callbacks())
	if err != nil {
		w.t.Fatalf("admission error: %v", err)
	}
	return got
}

// refuse admits press and requires that nothing was consumed.
func (w *reviewAdmissionWorld) refuse(press heldReleasePress) {
	w.t.Helper()
	before, consumed := w.state, len(w.consumed)
	if got := w.admit(press); got == heldContentFresh || len(w.consumed) != consumed || !reflect.DeepEqual(w.state, before) {
		w.t.Fatalf("press %+v admitted as %s; consumed %d times", press.Request, got, len(w.consumed)-consumed)
	}
}

// consumeOnce admits press, requires exactly one consumption of exactly that
// request, then requires a repeated press to be a replay consuming nothing.
func (w *reviewAdmissionWorld) consumeOnce(press heldReleasePress) {
	w.t.Helper()
	files := maps.Clone(w.files)
	before := w.state
	if got := w.admit(press); got != heldContentFresh || len(w.consumed) != 1 {
		w.t.Fatalf("current displayed press = %s; consumed %d times, want fresh once", got, len(w.consumed))
	}
	want := heldFreshnessState{Current: before.Current, Consumed: append(append([]heldContentRequest(nil), before.Consumed...), press.Request)}
	if !reflect.DeepEqual(w.consumed[0], want) {
		w.t.Fatalf("consumed %+v, want %+v", w.consumed[0], want)
	}
	if got := w.admit(press); got != heldContentReplay || len(w.consumed) != 1 {
		w.t.Fatalf("repeated press = %s; consumed %d times, want replay", got, len(w.consumed))
	}
	// Admission is a freshness fact only: it released and changed no file.
	if !maps.Equal(w.files, files) {
		w.t.Fatal("admission changed file content")
	}
}

func TestHeldReviewAdmissionPresentedRequestConsumesOnce(t *testing.T) {
	w := newReviewAdmissionWorld(t)
	text := w.mustPresent()
	w.observeDisplay(text, true)
	w.consumeOnce(pressOf(text.identity()))
}

// TestHeldReviewAdmissionDisplayBinding is the named regression for the
// request/display binding: without it, a press carrying the replacement
// request would be admitted on the old request's complete display.
func TestHeldReviewAdmissionDisplayBinding(t *testing.T) {
	for name, replace := range map[string]func(w *reviewAdmissionWorld, r *heldContentRequest){
		"path": func(w *reviewAdmissionWorld, r *heldContentRequest) {
			w.files["notes/moved.md"] = w.files[r.Path]
			r.Path = "notes/moved.md"
		},
		"content hash": func(w *reviewAdmissionWorld, r *heldContentRequest) {
			w.files[r.Path] = "replaced content\n"
			r.DisplayedHash = versionOf("replaced content\n")
		},
		"request id": func(_ *reviewAdmissionWorld, r *heldContentRequest) { r.ID = "request-2" },
		"revision":   func(_ *reviewAdmissionWorld, r *heldContentRequest) { r.Revision++ },
	} {
		t.Run(name, func(t *testing.T) {
			w := newReviewAdmissionWorld(t)
			old := w.mustPresent()
			w.observeDisplay(old, true)

			// One field of the request changes after presentation.
			replacement := w.state.Current
			replace(w, &replacement)
			if replacement == old.identity() || !replacement.valid() {
				t.Fatalf("replacement %+v is not a distinct valid request", replacement)
			}
			w.state = heldFreshnessState{Current: replacement}

			// The old display's press no longer names the current request.
			w.refuse(pressOf(old.identity()))
			// The new request substituted into the old press still has only
			// the old request's display behind it.
			w.refuse(pressOf(replacement))

			// Positive control: once the replacement itself is presented and
			// completely displayed, its own press consumes exactly once, and
			// the old display's press stays refused.
			current := w.mustPresent()
			if current.identity() != replacement {
				t.Fatalf("presented %+v, want %+v", current.identity(), replacement)
			}
			w.observeDisplay(current, true)
			w.consumeOnce(pressOf(replacement))
			w.refuse(pressOf(old.identity()))
		})
	}

	t.Run("bytes changed under the same request", func(t *testing.T) {
		w := newReviewAdmissionWorld(t)
		text := w.mustPresent()
		w.observeDisplay(text, true)
		w.files[text.identity().Path] = "changed after presentation\n"
		if got := w.admit(pressOf(text.identity())); got != heldContentStale || len(w.consumed) != 0 {
			t.Fatalf("press on changed bytes = %s; consumed %d times, want stale", got, len(w.consumed))
		}
	})
}

// TestHeldReviewAdmissionRequiresCompleteDisplay is the named regression for
// complete-display refusal: without it, a press would be admitted on rendering
// success alone or on a display observed as incomplete.
func TestHeldReviewAdmissionRequiresCompleteDisplay(t *testing.T) {
	failing := errors.New("renderer failed")
	for name, presented := range map[string]func(w *reviewAdmissionWorld) heldContentRequest{
		"rendered without attestation": func(w *reviewAdmissionWorld) heldContentRequest {
			return w.mustPresent().identity()
		},
		"incomplete attestation": func(w *reviewAdmissionWorld) heldContentRequest {
			text := w.mustPresent()
			w.observeDisplay(text, false)
			return text.identity()
		},
		"renderer error": func(w *reviewAdmissionWorld) heldContentRequest {
			if text, err := w.present(func(s string) (string, error) { return s, failing }); err == nil || text != (heldReviewText{}) {
				w.t.Fatal("failed renderer produced a presentation")
			}
			return w.state.Current
		},
		"renderer empty result": func(w *reviewAdmissionWorld) heldContentRequest {
			if text, err := w.present(func(string) (string, error) { return "", nil }); err == nil || text != (heldReviewText{}) {
				w.t.Fatal("empty renderer produced a presentation")
			}
			return w.state.Current
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newReviewAdmissionWorld(t)
			request := presented(w)
			w.refuse(pressOf(request))

			// Positive control: the same request consumes once only after an
			// explicit complete display observation of its presentation.
			text := w.mustPresent()
			w.observeDisplay(text, true)
			w.consumeOnce(pressOf(request))
		})
	}
}
