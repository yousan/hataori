package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// Only invented credentials in a disposable HTTPS fixture. Mocking the browser
// credential methods exercises unchanged ceremonies without using any device.
func TestDashboardSettingsAccountRefresh(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"consumed", "expired", "native", "unknown"} {
		t.Run(mode, func(t *testing.T) { settingsAccountRefresh(t, mode) })
	}
}

func settingsAccountRefresh(t *testing.T, mode string) {
	var mu sync.Mutex
	var unexpected, ceremonies []string
	var added, passkeyReads int
	firstList := true
	listRead, listRelease := make(chan struct{}), make(chan struct{})
	var listSeen, listDone sync.Once
	defer listDone.Do(func() { close(listRelease) })
	pageDir := os.Getenv("HATAORI_SETTINGS_PAGE")
	if pageDir == "" {
		pageDir = "../../internal/dashboard/page"
	}
	files := http.FileServer(http.Dir(pageDir))
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			if r.URL.Path == "/signin" {
				r.URL.Path = "/"
			}
			files.ServeHTTP(w, r)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		answer := func(v any) { json.NewEncoder(w).Encode(v) }
		auth := r.Header.Get("Authorization")
		if r.URL.Path == "/api/session" && r.Method == "GET" && auth == "Link synthetic-link" {
			expires := 600
			if mode == "expired" {
				expires = 0
			}
			answer(map[string]any{"session": "synthetic-link-session", "register": map[string]any{"token": "synthetic-link-proof", "expires_in": expires}})
			return
		}
		if auth != "Bearer synthetic-link-session" && auth != "Bearer synthetic-passkey-session" {
			unexpected = append(unexpected, "authorization:"+r.URL.Path)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == "POST" {
			ceremonies = append(ceremonies, r.URL.Path)
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("synthetic body: %v", err)
			}
			switch r.URL.Path {
			case "/api/passkeys/signin/begin":
				if body["check"] != true || auth != "Bearer synthetic-link-session" {
					unexpected = append(unexpected, "own-person-check")
				}
				answer(map[string]any{"ceremony": "synthetic-check", "options": map[string]any{"publicKey": map[string]any{"challenge": "Zml4dHVyZQ"}}})
			case "/api/passkeys/signin/finish":
				answer(map[string]any{"session": "synthetic-passkey-session", "register": map[string]any{"token": "synthetic-passkey-proof", "expires_in": 600}})
			case "/api/passkeys/register/begin":
				expected := "synthetic-link-proof"
				if auth == "Bearer synthetic-passkey-session" {
					expected = "synthetic-passkey-proof"
				}
				if body["register"] != expected {
					unexpected = append(unexpected, "registration-proof")
				}
				if mode == "expired" {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				answer(map[string]any{"ceremony": "synthetic-registration", "options": map[string]any{"publicKey": map[string]any{"challenge": "Zml4dHVyZQ", "rp": map[string]any{"name": "Synthetic"}, "user": map[string]any{"id": "Zml4dHVyZQ", "name": "synthetic-account", "displayName": "Synthetic"}, "pubKeyCredParams": []any{map[string]any{"type": "public-key", "alg": -7}}}}})
			case "/api/passkeys/register/finish":
				added++
				answer(map[string]any{})
			default:
				unexpected = append(unexpected, r.Method+":"+r.URL.Path)
				w.WriteHeader(http.StatusForbidden)
			}
			return
		}
		if r.Method != "GET" {
			unexpected = append(unexpected, r.Method+":"+r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/api/me":
			way := "web"
			if mode == "native" {
				way = "native"
			}
			if mode == "unknown" {
				way = "future-way"
			}
			checked := auth == "Bearer synthetic-passkey-session"
			if checked {
				passkeyReads++
			}
			answer(map[string]any{"person": "synthetic-account", "way": way, "passkey": checked})
		case "/api/passkeys":
			if firstList {
				firstList = false
				listSeen.Do(func() { close(listRead) })
				mu.Unlock()
				select {
				case <-listRelease:
				case <-r.Context().Done():
				}
				mu.Lock()
			}
			keys := []any{map[string]any{"id": "synthetic-existing", "made": "2026-01-01T00:00:00Z"}}
			for i := 0; i < added; i++ {
				keys = append(keys, map[string]any{"id": fmt.Sprintf("synthetic-added-%d", i), "made": "2026-01-01T00:00:00Z"})
			}
			answer(keys)
		case "/api/act/may", "/api/operate/may", "/api/dashboard-access":
			answer(map[string]any{"may": false})
		case "/api/scopes":
			answer([]any{map[string]any{"key": "synthetic", "name": "Synthetic channel"}})
		case "/api/threads", "/api/layout", "/api/limits", "/api/clients", "/api/pluginviews":
			answer([]any{})
		case "/api/hostterminals":
			w.WriteHeader(http.StatusForbidden)
		case "/api/events":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, ": synthetic fixture\n\n")
			w.(http.Flusher).Flush()
			mu.Unlock()
			<-r.Context().Done()
			mu.Lock()
		default:
			unexpected = append(unexpected, r.Method+":"+r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(s.Close)
	b := newBrowser(t, "--ignore-certificate-errors", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1")
	b.call("Page.enable", map[string]any{})
	b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": `window.__pageMarker={};window.__errors=[];addEventListener('error',e=>__errors.push(e.message));const bytes=()=>new Uint8Array([1,2,3]).buffer;const credential=()=>({id:'synthetic-credential',rawId:bytes(),type:'public-key',response:{clientDataJSON:bytes(),authenticatorData:bytes(),signature:bytes(),userHandle:bytes(),attestationObject:bytes(),getTransports:()=>[]},getClientExtensionResults:()=>({credProps:{rk:true}})});Object.defineProperty(navigator.credentials,'get',{value:async()=>credential()});Object.defineProperty(navigator.credentials,'create',{value:async()=>credential()});`})
	b.call("Page.navigate", map[string]any{"url": s.URL + "/signin#t=synthetic-link"})
	b.until("synthetic account loaded", `document.querySelector('.me-name')?.textContent==='synthetic-account'`)
	b.until("synthetic channel option", `!!document.querySelector('.channel-filter input[type=checkbox]')`)
	b.openSidebarFilters()
	b.click(`.channel-filter > details > summary`)
	b.click(`.channel-filter input[type=checkbox]`)
	b.until("real person-scoped filter is persisted", `Object.keys(localStorage).some(k=>k.startsWith('hataori.channels')) && !document.querySelector('.channel-filter input[type=checkbox]').checked`)
	b.click(`[data-app-view=settings]`)
	b.click(`[data-settings-category=account]`)
	waitSettingsFixture(t, "passkey availability", listRead)
	b.until("pending availability does not offer an action", `!!document.querySelector('[data-settings-account]') && !document.querySelector('[data-tool=passkeys]')`)
	listDone.Do(func() { close(listRelease) })
	b.until("own-person read permits list action", `!!document.querySelector('[data-tool=passkeys]')`)
	expected := "tree.byLink"
	if mode == "native" {
		expected = "settings.byNative"
	}
	if mode == "unknown" {
		expected = "settings.methodUnknown"
	}
	b.until("truthful initial sign-in method", fmt.Sprintf(`document.querySelector('[data-sign-in-method]')?.dataset.signInMethod===%q`, expected))
	if mode == "consumed" || mode == "expired" {
		b.click(`[data-tool=passkeys]`)
		b.until("original dialog open", `!!document.querySelector('dialog.passkeys[open] [data-passkey-id=synthetic-existing]')`)
		b.eval(`window.__dialog=document.querySelector('dialog.passkeys');window.__marker=__pageMarker;window.__channelState=JSON.stringify(Object.keys(localStorage).filter(k=>k.startsWith('hataori.channels')).map(k=>[k,localStorage.getItem(k)]));true`, nil)
		if mode == "consumed" {
			b.click(`[data-passkey=add]`)
			b.until("fresh link proof consumed", `!!document.querySelector('[data-passkey-id=synthetic-added-0]') && !document.querySelector('[data-passkey=add]').disabled`)
			b.until("consuming proof alone leaves sign-in method", `document.querySelector('[data-sign-in-method]').dataset.signInMethod==='tree.byLink'`)
		}
		b.click(`[data-passkey=add]`)
		if mode == "consumed" {
			b.until("fallback registration finished", `!!document.querySelector('[data-passkey-id=synthetic-added-1]') && !document.querySelector('[data-passkey=add]').disabled`)
		} else {
			b.until("refused registration is not a fake save", `!!document.querySelector('[data-passkey-error=needsProof]') && document.querySelectorAll('[data-passkey-id]').length===1 && !document.querySelector('[data-passkey=add]').disabled`)
		}
		b.until("adopted session refreshes method without reload or dialog replacement", `document.querySelector('[data-sign-in-method]')?.dataset.signInMethod==='tree.byPasskey' && document.querySelector('dialog.passkeys[open]')===__dialog && __pageMarker===__marker && JSON.stringify(Object.keys(localStorage).filter(k=>k.startsWith('hataori.channels')).map(k=>[k,localStorage.getItem(k)]))===__channelState`)
	}
	b.until("no browser errors", `__errors.length===0`)
	mu.Lock()
	defer mu.Unlock()
	if len(unexpected) != 0 {
		t.Errorf("unexpected requests: %v", unexpected)
	}
	want := []string{}
	if mode == "consumed" {
		want = []string{"/api/passkeys/register/begin", "/api/passkeys/register/finish", "/api/passkeys/signin/begin", "/api/passkeys/signin/finish", "/api/passkeys/register/begin", "/api/passkeys/register/finish"}
	}
	if mode == "expired" {
		want = []string{"/api/passkeys/signin/begin", "/api/passkeys/signin/finish", "/api/passkeys/register/begin"}
	}
	if strings.Join(ceremonies, ",") != strings.Join(want, ",") {
		t.Errorf("ceremonies=%v want %v", ceremonies, want)
	}
	if (mode == "consumed" || mode == "expired") && passkeyReads == 0 {
		t.Error("account was not reread using adopted session")
	}
}

func waitSettingsFixture(t *testing.T, name string, ready <-chan struct{}) {
	t.Helper()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatalf("synthetic %s request was not received", name)
	}
}
