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
	"unicode"

	"github.com/yousan/hataori/internal/control"
)

// The committed page talks only to this made-up test instance. Real core/HTTP
// authority is covered separately by TestChannelNameHTTPReadWriteRefusalAndRequestChecks.
func TestDashboardChannelNameSettings(t *testing.T) {
	for _, lang := range []string{"en", "ja"} {
		t.Run(lang, func(t *testing.T) {
			var mu sync.Mutex
			value := control.ChannelName{Scope: "garden", Configured: "Synthetic garden", Version: "v1"}
			writes := 0
			refuse, mismatch, readFailure := false, false, false
			page := os.Getenv("HATAORI_CHANNEL_NAME_PAGE")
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
				if r.Header.Get("Authorization") != "Bearer synthetic-name-session" {
					w.WriteHeader(401)
					return
				}
				answer := func(v any) { w.Header().Set("Content-Type", "application/json"); json.NewEncoder(w).Encode(v) }
				switch r.URL.Path {
				case "/api/settings/channel-name":
					if r.Method == "POST" {
						writes++
						var in control.ChannelName
						if json.NewDecoder(r.Body).Decode(&in) != nil || in.Scope != value.Scope || in.Version != value.Version || refuse {
							w.WriteHeader(409)
							return
						}
						// The same rule as core's SetChannelName, answered as the real handler does.
						if strings.TrimSpace(in.Name) != in.Name || strings.ContainsFunc(in.Name, unicode.IsControl) {
							http.Error(w, "invalid channel name", http.StatusBadRequest)
							return
						}
						value.Name = in.Name
						value.Version = fmt.Sprint(writes + 1)
					}
					if r.Method == "GET" && readFailure {
						w.WriteHeader(500)
						return
					}
					actual := value
					if r.Method == "GET" && mismatch {
						actual.Name = "Intervening synthetic edit"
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
			b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": `localStorage.setItem('hataori-session','synthetic-name-session');`})
			b.call("Page.navigate", map[string]any{"url": s.URL + "/?lang=" + lang})
			b.until("test account", `document.querySelector('.me-name')?.textContent==='synthetic-owner'`)
			b.click(`[data-app-view=settings]`)
			b.click(`[data-settings-category=connections]`)
			b.until("channel selector", `!!document.querySelector('[data-channel-name-settings] select')`)
			mu.Lock()
			if writes != 0 {
				t.Error("opening settings wrote configuration")
			}
			mu.Unlock()
			b.eval(`(()=>{let e=document.querySelector('[data-channel-name-settings] select');e.value='garden';e.dispatchEvent(new Event('change',{bubbles:true}));return true})()`, nil)
			b.click(`[data-channel-name=read]`)
			b.until("authorized current value", `document.querySelector('[data-channel-name=input]')?.value===''`)
			channelScreenshot(t, b, "channel-name-before-"+lang)
			b.eval(`(()=>{let e=document.querySelector('[data-channel-name=input]');Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set.call(e,'架空の庭');e.dispatchEvent(new Event('input',{bubbles:true}));return true})()`, nil)
			b.click(`[data-channel-name=save]`)
			b.until("actual saved read back", `document.querySelector('[data-channel-name-result=saved]')?.textContent.includes('架空の庭')`)
			mu.Lock()
			if value.Name != "架空の庭" || writes != 1 {
				t.Error("save did not reach fixture")
			}
			mu.Unlock()
			// A pasted name with a trailing space is saved trimmed and read back as such.
			setName := func(v string) {
				b.eval(fmt.Sprintf(`(()=>{let e=document.querySelector('[data-channel-name=input]');Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set.call(e,%q);e.dispatchEvent(new Event('input',{bubbles:true}));return true})()`, v), nil)
			}
			setName("Synthetic team ")
			b.click(`[data-channel-name=save]`)
			b.until("trailing space saved trimmed", `document.querySelector('[data-channel-name-result=saved]')?.textContent.includes('Synthetic team') && document.querySelector('[data-channel-name=input]')?.value==='Synthetic team'`)
			mu.Lock()
			if value.Name != "Synthetic team" || writes != 2 {
				t.Errorf("trimmed save: name %q after %d writes", value.Name, writes)
			}
			mu.Unlock()
			// A name refused as invalid keeps the form and the typed text.
			setName("Synthetic\tteam")
			b.click(`[data-channel-name=save]`)
			b.until("invalid name keeps form and text", `!!document.querySelector('[data-channel-name-result=invalid]') && !!document.querySelector('[data-channel-name=save]') && document.querySelector('[data-channel-name=input]')?.value==='Synthetic\tteam'`)
			mu.Lock()
			if value.Name != "Synthetic team" || writes != 3 {
				t.Errorf("invalid save: name %q after %d writes", value.Name, writes)
			}
			mu.Unlock()
			setName("架空の庭")
			b.click(`[data-channel-name=save]`)
			b.until("save after invalid", `document.querySelector('[data-channel-name-result=saved]')?.textContent.includes('架空の庭')`)
			mu.Lock()
			refuse = true
			mu.Unlock()
			b.click(`[data-channel-name=save]`)
			b.until("stale result cannot claim saved", `!!document.querySelector('[data-channel-name-result=error]') && !document.querySelector('[data-channel-name=save]')`)
			b.click(`[data-channel-name=read]`)
			b.until("reload exact current value", `document.querySelector('[data-channel-name=input]')?.value==='架空の庭'`)
			mu.Lock()
			refuse = false
			mismatch = true
			mu.Unlock()
			b.click(`[data-channel-name=save]`)
			b.until("mismatched read-back cannot claim saved", `!!document.querySelector('[data-channel-name-result=error]') && !document.querySelector('[data-channel-name-result=saved]') && !document.querySelector('[data-channel-name=save]')`)
			mu.Lock()
			mismatch = false
			mu.Unlock()
			b.click(`[data-channel-name=read]`)
			b.until("read after mismatch", `document.querySelector('[data-channel-name=input]')?.value==='架空の庭'`)
			mu.Lock()
			readFailure = true
			mu.Unlock()
			b.click(`[data-channel-name=save]`)
			b.until("failed read-back cannot claim saved", `!!document.querySelector('[data-channel-name-result=error]') && !document.querySelector('[data-channel-name-result=saved]') && !document.querySelector('[data-channel-name=save]')`)
			mu.Lock()
			readFailure = false
			mu.Unlock()
			b.click(`[data-channel-name=read]`)
			b.until("read after failure", `document.querySelector('[data-channel-name=input]')?.value==='架空の庭'`)
			b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 390, "height": 844, "deviceScaleFactor": 1, "mobile": false})
			b.until("narrow form remains reachable", `document.querySelector('[data-channel-name=save]').getBoundingClientRect().width>0`)
			b.eval(`document.querySelector('[data-channel-name=save]').scrollIntoView({block:"center"});true`, nil)
			channelScreenshot(t, b, "channel-name-after-narrow-"+lang)
		})
	}
}
