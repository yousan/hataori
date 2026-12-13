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

	"github.com/yousan/hataori/internal/control"
)

// This loopback test instance contains only made-up records and account data.
// Core/HTTP tests separately prove actual authority and database removal.
func TestDashboardTrustWithdrawal(t *testing.T) {
	for _, lang := range []string{"en", "ja"} {
		t.Run(lang, func(t *testing.T) {
			var mu sync.Mutex
			record := control.TrustedFile{ID: 1, Scope: "garden", Repo: "https://example.test/garden.git", File: ".mcp.json", By: "synthetic-owner", At: time.Unix(1000, 0).UTC()}
			other := record
			other.ID = 2
			other.File = "notes.json"
			exists := true
			version := "v1"
			writes := 0
			proofChecks := 0
			refuse, mismatch, readFailure, needProof := false, false, false, false
			page := os.Getenv("HATAORI_TRUST_WITHDRAWAL_PAGE")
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
				if r.Header.Get("Authorization") != "Bearer synthetic-trust-session" {
					w.WriteHeader(401)
					return
				}
				answer := func(v any) { w.Header().Set("Content-Type", "application/json"); json.NewEncoder(w).Encode(v) }
				switch r.URL.Path {
				case "/api/settings/trust-withdrawal":
					if r.Method == "POST" {
						if needProof {
							w.WriteHeader(428)
							return
						}
						var in struct {
							Scope   string `json:"scope"`
							ID      int64  `json:"id"`
							Version string `json:"version"`
							Confirm int64  `json:"confirm"`
						}
						if json.NewDecoder(r.Body).Decode(&in) != nil || in.ID != 1 || in.Confirm != 1 || in.Scope != record.Scope || in.Version != version || refuse {
							w.WriteHeader(409)
							return
						}
						if !exists {
							w.WriteHeader(404)
							return
						}
						writes++
						exists = false
						answer(control.TrustWithdrawalReceipt{Scope: record.Scope, ID: 1, Removed: true})
						return
					}
					if readFailure {
						w.WriteHeader(500)
						return
					}
					if !exists && !mismatch {
						w.WriteHeader(404)
						return
					}
					answer(control.TrustWithdrawal{Record: record, Version: version})
				case "/api/trusts":
					list := []control.TrustedFile{other}
					if exists {
						list = append([]control.TrustedFile{record}, list...)
					}
					answer(list)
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
			b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": `localStorage.setItem('hataori-session','synthetic-trust-session');`})
			b.call("Page.navigate", map[string]any{"url": s.URL + "/?lang=" + lang})
			b.until("synthetic account", `document.querySelector('.me-name')?.textContent==='synthetic-owner'`)
			b.click(`[data-app-view=settings]`)
			b.click(`[data-settings-category=permissions]`)
			b.until("available trust list", `!!document.querySelector('[data-tool=trusts]')`)
			b.click(`[data-tool=trusts]`)
			b.until("made-up trust", `!!document.querySelector('[data-trust-id="1"]')`)
			read := func() {
				t.Helper()
				b.click(`[data-trust-id="1"] [data-trust-withdrawal-action=read]`)
				b.until("fresh exact record", `!!document.querySelector('[data-trust-id="1"] [data-trust-withdrawal-action=confirm]')`)
			}
			remove := func() {
				t.Helper()
				b.until("confirmation required", `document.querySelector('[data-trust-id="1"] [data-trust-withdrawal-action=withdraw]')?.disabled===true`)
				b.click(`[data-trust-id="1"] [data-trust-withdrawal-action=confirm]`)
				b.click(`[data-trust-id="1"] [data-trust-withdrawal-action=withdraw]`)
			}
			failed := func(name string) {
				t.Helper()
				b.until(name, `!!document.querySelector('[data-trust-withdrawal-error]')&&!document.querySelector('[data-trust-withdrawal-saved]')&&!document.querySelector('[data-trust-id="1"] [data-trust-withdrawal-action=withdraw]')`)
			}
			read()
			channelScreenshot(t, b, "trust-withdrawal-before-"+lang)
			mu.Lock()
			if writes != 0 {
				t.Error("opening or reading withdrew trust")
			}
			refuse = true
			mu.Unlock()
			remove()
			failed("POST stale refusal")
			mu.Lock()
			refuse = false
			mu.Unlock()
			read()
			mu.Lock()
			readFailure = true
			mu.Unlock()
			remove()
			failed("failed read-back cannot claim removal")
			mu.Lock()
			readFailure = false
			exists = true
			version = "retrust-2"
			mu.Unlock()
			read()
			mu.Lock()
			mismatch = true
			mu.Unlock()
			remove()
			failed("record still present cannot claim removal")
			mu.Lock()
			mismatch = false
			exists = true
			version = "retrust-3"
			mu.Unlock()
			read()
			b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 390, "height": 844, "deviceScaleFactor": 1, "mobile": false})
			b.click(`[data-trust-id="1"] [data-trust-withdrawal-action=confirm]`)
			mu.Lock()
			needProof = true
			mu.Unlock()
			b.eval(`document.querySelector('[data-trust-id="1"] [data-trust-withdrawal-action=withdraw]').scrollIntoView({block:"center"});document.querySelector('[data-trust-id="1"] [data-trust-withdrawal-action=withdraw]').focus();true`, nil)
			b.key("Enter", "Enter", 13, 0, "\r")
			b.until("actual removal read-back", `!!document.querySelector('[data-trust-withdrawal-saved]')&&!document.querySelector('[data-trust-id="1"]')&&!!document.querySelector('[data-trust-id="2"]')`)
			mu.Lock()
			if writes != 3 || proofChecks != 1 || exists {
				t.Error("withdraw/read-back flow did not reach fixture")
			}
			mu.Unlock()
			channelScreenshot(t, b, "trust-withdrawal-after-narrow-"+lang)
		})
	}
}
