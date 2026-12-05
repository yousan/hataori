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

	"github.com/yousan/hataori/internal/control"
)

// Synthetic same-origin UI evidence only; actual scheduler and HTTP authority tests
// live in core/dashboard. No daemon, real configuration or provider is used.
func TestDashboardConversationLimitSettings(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"en", "ja"} {
		t.Run(lang, func(t *testing.T) {
			var mu sync.Mutex
			value := control.ConversationLimit{Scope: "garden", Configured: 1, Limit: 1, Version: "v1"}
			writes := 0
			needProof := false
			proofChecks := 0
			refuse, mismatch, readFailure := false, false, false
			page := os.Getenv("HATAORI_CONVERSATION_LIMIT_PAGE")
			if page == "" {
				page = "../../internal/dashboard/page"
			}
			files := http.FileServer(http.Dir(page))
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasPrefix(r.URL.Path, "/api/") {
					files.ServeHTTP(w, r)
					return
				}
				mu.Lock()
				defer mu.Unlock()
				if r.Header.Get("Authorization") != "Bearer synthetic-limit-session" {
					w.WriteHeader(401)
					return
				}
				answer := func(v any) { w.Header().Set("Content-Type", "application/json"); json.NewEncoder(w).Encode(v) }
				switch r.URL.Path {
				case "/api/settings/conversation-limit":
					if r.Method == "POST" {
						if needProof {
							w.WriteHeader(428)
							return
						}
						writes++
						var in struct {
							control.ConversationLimit
							Confirm int `json:"confirm"`
						}
						if json.NewDecoder(r.Body).Decode(&in) != nil || in.Scope != value.Scope || in.Version != value.Version || in.Confirm != in.Limit || refuse {
							w.WriteHeader(409)
							return
						}
						value.Limit = in.Limit
						value.Version = fmt.Sprint(writes + 1)
					}
					if r.Method == "GET" && readFailure {
						w.WriteHeader(500)
						return
					}
					actual := value
					if r.Method == "GET" && mismatch {
						actual.Version = "intervening-synthetic-version"
					}
					answer(actual)
				case "/api/act/check":
					proofChecks++
					needProof = false
					answer(map[string]string{"needs": "none"})
				case "/api/me":
					answer(map[string]any{"person": "synthetic-owner", "way": "local", "passkey": false})
				case "/api/scopes":
					answer([]any{map[string]any{"key": "garden", "name": "Synthetic garden"}})
				case "/api/act/may", "/api/operate/may", "/api/dashboard-access":
					answer(map[string]bool{"may": false})
				case "/api/events":
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, ": synthetic\n\n")
					w.(http.Flusher).Flush()
					mu.Unlock()
					<-r.Context().Done()
					mu.Lock()
				default:
					if r.Method != "GET" {
						t.Errorf("unexpected write %s", r.URL.Path)
						w.WriteHeader(403)
						return
					}
					answer([]any{})
				}
			}))
			t.Cleanup(s.Close)
			b := newBrowser(t, "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1")
			b.call("Page.enable", map[string]any{})
			b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": `localStorage.setItem('hataori-session','synthetic-limit-session');`})
			b.call("Page.navigate", map[string]any{"url": s.URL + "/?lang=" + lang})
			b.until("synthetic account", `document.querySelector('.me-name')?.textContent==='synthetic-owner'`)
			b.click(`[data-app-view=settings]`)
			b.click(`[data-settings-category=limits]`)
			b.until("limit scope selector", `!!document.querySelector('[data-conversation-limit-settings] select')`)
			b.eval(`(()=>{let e=document.querySelector('[data-conversation-limit-settings] select');e.value='garden';e.dispatchEvent(new Event('change',{bubbles:true}));return true})()`, nil)
			b.click(`[data-conversation-limit=read]`)
			b.until("inherited current value", `document.querySelector('[data-conversation-limit=input]')?.value==='1'`)
			channelScreenshot(t, b, "conversation-limit-before-"+lang)
			b.eval(`(()=>{let e=document.querySelector('[data-conversation-limit=input]');Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set.call(e,'2');e.dispatchEvent(new Event('input',{bubbles:true}));return true})()`, nil)
			mu.Lock()
			needProof = true
			if writes != 0 {
				t.Error("opening/reading/selecting changed cap")
			}
			mu.Unlock()
			b.until("confirmation required", `document.querySelector('[data-conversation-limit=save]')?.disabled===true`)
			b.click(`[data-conversation-limit=confirm]`)
			b.click(`[data-conversation-limit=save]`)
			b.until("committed cap read back", `document.querySelector('[data-conversation-limit-result=saved]')?.textContent.includes('2')`)
			mu.Lock()
			if writes != 1 || value.Limit != 2 || proofChecks != 1 {
				t.Error("save did not reach fixture")
			}
			refuse = true
			mu.Unlock()
			b.until("confirmation required", `document.querySelector('[data-conversation-limit=save]')?.disabled===true`)
			b.click(`[data-conversation-limit=confirm]`)
			b.click(`[data-conversation-limit=save]`)
			b.until("POST refusal", `!!document.querySelector('[data-conversation-limit-result=error]')&&!document.querySelector('[data-conversation-limit=save]')`)
			b.click(`[data-conversation-limit=read]`)
			b.until("reload current cap", `document.querySelector('[data-conversation-limit=input]')?.value==='2'`)
			mu.Lock()
			refuse = false
			mismatch = true
			mu.Unlock()
			b.until("confirmation required", `document.querySelector('[data-conversation-limit=save]')?.disabled===true`)
			b.click(`[data-conversation-limit=confirm]`)
			b.click(`[data-conversation-limit=save]`)
			b.until("mismatched committed version cannot claim saved", `!!document.querySelector('[data-conversation-limit-result=error]')&&!document.querySelector('[data-conversation-limit-result=saved]')&&!document.querySelector('[data-conversation-limit=save]')`)
			mu.Lock()
			mismatch = false
			mu.Unlock()
			b.click(`[data-conversation-limit=read]`)
			b.until("recovered read", `document.querySelector('[data-conversation-limit=input]')?.value==='2'`)
			mu.Lock()
			readFailure = true
			mu.Unlock()
			b.until("confirmation required", `document.querySelector('[data-conversation-limit=save]')?.disabled===true`)
			b.click(`[data-conversation-limit=confirm]`)
			b.click(`[data-conversation-limit=save]`)
			b.until("failed read-back cannot claim saved", `!!document.querySelector('[data-conversation-limit-result=error]')&&!document.querySelector('[data-conversation-limit-result=saved]')&&!document.querySelector('[data-conversation-limit=save]')`)
			mu.Lock()
			readFailure = false
			mu.Unlock()
			b.click(`[data-conversation-limit=read]`)
			b.until("fresh read after failure", `document.querySelector('[data-conversation-limit=input]')?.value==='2'`)
			b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 390, "height": 844, "deviceScaleFactor": 1, "mobile": false})
			b.until("confirmation required", `document.querySelector('[data-conversation-limit=save]')?.disabled===true`)
			b.click(`[data-conversation-limit=confirm]`)
			b.eval(`document.querySelector('[data-conversation-limit=save]').scrollIntoView({block:"center"});document.querySelector('[data-conversation-limit=save]').focus();true`, nil)
			b.key("Enter", "Enter", 13, 0, "\r")
			b.until("keyboard narrow save", `!!document.querySelector('[data-conversation-limit-result=saved]')`)
			channelScreenshot(t, b, "conversation-limit-after-narrow-"+lang)
		})
	}
}
