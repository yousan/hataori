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

// Synthetic same-origin UI evidence only; real launch and HTTP authority tests
// live in core/dashboard. No daemon, real configuration or provider is used.
func TestDashboardWorkerEffortSettings(t *testing.T) {
	for _, lang := range []string{"en", "ja"} {
		t.Run(lang, func(t *testing.T) {
			var mu sync.Mutex
			value := control.WorkerEffort{Scope: "garden", Agent: "fixture-agent", Configured: "medium", Effective: "medium", Version: "v1"}
			writes := 0
			refuse, mismatch, readFailure := false, false, false
			page := os.Getenv("HATAORI_WORKER_EFFORT_PAGE")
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
				if r.Header.Get("Authorization") != "Bearer synthetic-effort-session" {
					w.WriteHeader(401)
					return
				}
				answer := func(v any) { w.Header().Set("Content-Type", "application/json"); json.NewEncoder(w).Encode(v) }
				switch r.URL.Path {
				case "/api/settings/worker-effort":
					if r.Method == "POST" {
						writes++
						var in control.WorkerEffort
						if json.NewDecoder(r.Body).Decode(&in) != nil || in.Scope != value.Scope || in.Version != value.Version || refuse {
							w.WriteHeader(409)
							return
						}
						value.Effort = in.Effort
						value.Effective = in.Effort
						if value.Effective == "" {
							value.Effective = value.Configured
						}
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
			b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": `localStorage.setItem('hataori-session','synthetic-effort-session');`})
			b.call("Page.navigate", map[string]any{"url": s.URL + "/?lang=" + lang})
			b.until("synthetic account", `document.querySelector('.me-name')?.textContent==='synthetic-owner'`)
			b.click(`[data-app-view=settings]`)
			b.click(`[data-settings-category=agents]`)
			b.until("effort scope selector", `!!document.querySelector('[data-worker-effort-settings] select')`)
			b.eval(`(()=>{let e=document.querySelector('[data-worker-effort-settings] select');e.value='garden';e.dispatchEvent(new Event('change',{bubbles:true}));return true})()`, nil)
			b.click(`[data-worker-effort=read]`)
			b.until("inherited current value", `document.querySelector('[data-worker-effort=input]')?.value===''`)
			channelScreenshot(t, b, "worker-effort-before-"+lang)
			b.eval(`(()=>{let e=document.querySelector('[data-worker-effort=input]');e.value='high';e.dispatchEvent(new Event('change',{bubbles:true}));return true})()`, nil)
			mu.Lock()
			if writes != 0 {
				t.Error("opening/reading/selecting changed preference")
			}
			mu.Unlock()
			b.click(`[data-worker-effort=save]`)
			b.until("committed preference read back", `document.querySelector('[data-worker-effort-result=saved]')?.textContent.includes('high')`)
			mu.Lock()
			if writes != 1 || value.Effort != "high" {
				t.Error("save did not reach fixture")
			}
			refuse = true
			mu.Unlock()
			b.click(`[data-worker-effort=save]`)
			b.until("POST refusal", `!!document.querySelector('[data-worker-effort-result=error]')&&!document.querySelector('[data-worker-effort=save]')`)
			b.click(`[data-worker-effort=read]`)
			b.until("reload current preference", `document.querySelector('[data-worker-effort=input]')?.value==='high'`)
			mu.Lock()
			refuse = false
			mismatch = true
			mu.Unlock()
			b.click(`[data-worker-effort=save]`)
			b.until("mismatched committed version cannot claim saved", `!!document.querySelector('[data-worker-effort-result=error]')&&!document.querySelector('[data-worker-effort-result=saved]')&&!document.querySelector('[data-worker-effort=save]')`)
			mu.Lock()
			mismatch = false
			mu.Unlock()
			b.click(`[data-worker-effort=read]`)
			b.until("recovered read", `document.querySelector('[data-worker-effort=input]')?.value==='high'`)
			mu.Lock()
			readFailure = true
			mu.Unlock()
			b.click(`[data-worker-effort=save]`)
			b.until("failed read-back cannot claim saved", `!!document.querySelector('[data-worker-effort-result=error]')&&!document.querySelector('[data-worker-effort-result=saved]')&&!document.querySelector('[data-worker-effort=save]')`)
			mu.Lock()
			readFailure = false
			mu.Unlock()
			b.click(`[data-worker-effort=read]`)
			b.until("fresh read after failure", `document.querySelector('[data-worker-effort=input]')?.value==='high'`)
			b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 390, "height": 844, "deviceScaleFactor": 1, "mobile": false})
			b.eval(`document.querySelector('[data-worker-effort=save]').scrollIntoView({block:"center"});document.querySelector('[data-worker-effort=save]').focus();true`, nil)
			b.key("Enter", "Enter", 13, 0, "\r")
			b.until("keyboard narrow save", `!!document.querySelector('[data-worker-effort-result=saved]')`)
			channelScreenshot(t, b, "worker-effort-after-narrow-"+lang)
		})
	}
}
