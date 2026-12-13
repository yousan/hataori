package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/wire"
)

// A selected thread follows real idle switches through the daemon, including
// a switch back and reconnect. Historical sessions have different model/effort
// values, so retaining either earlier snapshot cannot satisfy the DOM checks.
func TestDashboardAgentSwitch(t *testing.T) {
	t.Parallel()
	for _, scoped := range []bool{false, true} {
		name := "owner"
		if scoped {
			name = "scoped read without text"
		}
		t.Run(name, func(t *testing.T) {
			r := newChatRoot(t, func(cfg map[string]any) {
				cfg["agent"] = fake.Name
				cfg["dashboard"] = map[string]any{"listen": heldPort(t)}
				cfg["scopes"] = []map[string]any{
					{"key": "c1", "client": fakeSurface, "enabled": true},
					{"key": "c2", "client": fakeSurface, "enabled": true},
				}
				cfg["adapters"].(map[string]any)[secondAgent] = fake.Config{
					Command: []string{os.Args[0], "fake"}, Env: []string{"PATH=" + os.Getenv("PATH")},
					ReportModel: "second-reported-model", ReportEffort: "high",
				}
			})
			if scoped {
				hooksAt(t, r.root).dashboard = func(c *control.Caller) {
					c.Principal, c.Scopes, c.May, c.NoText = "reader", []string{"c1"}, control.OpRead, true
				}
			}
			stop := runDaemon(t, r.root)
			r.connected(t)
			c, err := wire.Dial(r.root)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			repo := bareRepo(t)
			start := func(scope, model, effort string) control.ThreadID {
				t.Helper()
				id, err := c.Start(ctx, control.StartRequest{Key: "start-" + scope, Scope: scope, Thread: "thread-" + scope,
					Repo: repo, Model: model, Effort: effort, Input: control.Input{Text: "reply original-session-marker"}})
				if err != nil {
					t.Fatal(err)
				}
				return id
			}
			id := start("c1", "first-model", "low")
			settled := func(agent, model, effort string) control.ThreadInfo {
				t.Helper()
				var d control.ThreadDetail
				eventually(t, "the authoritative current session to settle", 30*time.Second, func() bool {
					d, err = c.Thread(ctx, id, 0, 0)
					return err == nil && d.State == control.Idle && d.Agent == agent && d.Model == model && d.Effort == effort
				})
				return d.ThreadInfo
			}
			initial := settled(fake.Name, "first-model", "low")
			// Only the selected thread exists yet: record its actual host's
			// directory, then compare each replacement host with that directory.
			dirs, err := filepath.Glob(filepath.Join(r.root, "state", "sessions", "*"))
			if err != nil || len(dirs) != 1 {
				t.Fatalf("initial session directories: %v, %v", dirs, err)
			}
			first, ok, err := host.ReadSpec(dirs[0])
			if err != nil || !ok || first.Dir == "" {
				t.Fatalf("initial host: %+v, %v, %v", first, ok, err)
			}
			if err := os.WriteFile(filepath.Join(first.Dir, "agent-switch-marker"), []byte("keep workspace\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			workspace, err := c.Workspace(ctx, id)
			if err != nil || workspace.Branch == "" || workspace.Uncommitted != 1 {
				t.Fatalf("initial workspace: %+v, %v", workspace, err)
			}
			other := start("c2", "other-scope-model", "high")
			base, session := dashSignIn(t, r.root)
			b := newBrowser(t)
			b.call("Page.enable", map[string]any{})
			b.call("Page.navigate", map[string]any{"url": signinLink(t, r.root)})
			row := fmt.Sprintf(`[data-section=threads] .row[data-thread="%d"]`, id)
			b.until("the selected thread's row", fmt.Sprintf(`!!document.querySelector(%q)`, row))
			b.click(row)
			b.until("the connected dashboard", `document.querySelector('.live')?.dataset.live === 'on'`)
			b.eval(`window.__agentSwitchDocument = true`, nil)

			// Read the same HTTP API the page reads, using its caller policy.
			// The socket owner remains separate and performs the switches.
			matches := func(want control.ThreadInfo) {
				t.Helper()
				code, body := dashGet(t, base, session, "/api/threads")
				var ts []control.ThreadInfo
				if err := json.Unmarshal([]byte(body), &ts); code != http.StatusOK || err != nil {
					t.Fatalf("threads: %d %s, %v", code, body, err)
				}
				var current *control.ThreadInfo
				wantCount := 2
				if scoped {
					wantCount = 1
				}
				if len(ts) != wantCount {
					t.Fatalf("dashboard listed %d threads, want %d", len(ts), wantCount)
				}
				for i := range ts {
					if scoped && ts[i].ID == other {
						t.Fatal("scoped list exposed the other scope")
					}
					if scoped && (ts[i].Title != "" || ts[i].Last != "") {
						t.Fatalf("NoText list exposed text: %+v", ts[i])
					}
					if ts[i].ID == id {
						current = &ts[i]
					}
				}
				if current == nil || current.Agent != want.Agent || current.Model != want.Model || current.Effort != want.Effort ||
					current.ID != initial.ID || current.Repo != initial.Repo || current.Scope != initial.Scope || !current.Created.Equal(initial.Created) {
					t.Fatalf("dashboard list: %+v; authoritative thread: %+v", current, want)
				}
				code, body = dashGet(t, base, session, fmt.Sprintf("/api/thread?thread=%d", other))
				wantCode := http.StatusOK
				if scoped {
					wantCode = http.StatusNotFound
				}
				if code != wantCode {
					t.Fatalf("other scope detail: %d %s, want %d", code, body, wantCode)
				}
				code, body = dashGet(t, base, session, fmt.Sprintf("/api/workspace?thread=%d", id))
				var ws control.WorkspaceState
				if err := json.Unmarshal([]byte(body), &ws); code != http.StatusOK || err != nil || !reflect.DeepEqual(ws, workspace) {
					t.Fatalf("workspace changed: %d %s, %v; want %+v", code, body, err, workspace)
				}
				fields, _ := json.Marshal(map[string]string{"agent": current.Agent, "model": current.Model, "effort": current.Effort,
					"repo": current.Repo, "branch": ws.Branch, "uncommitted": "1", "turns": strconv.Itoa(want.Turns)})
				b.until("Details to match the current API agent, model, effort and workspace", fmt.Sprintf(`(() => {
					const d = document.querySelector('.details [data-details="%d"]');
					return !!d && Object.entries(%s).every(([key, value]) => d.querySelector('[data-field="' + key + '"] dd')?.textContent === value);
				})()`, id, fields))
				if scoped {
					b.until("no row from the other scope", fmt.Sprintf(`!document.querySelector('.tree [data-thread="%d"]')`, other))
				}
				t.Logf("thread %d: Details matches API agent=%s model=%s effort=%s; workspace retained", id, current.Agent, current.Model, current.Effort)
			}
			matches(initial)
			switchTo := func(key, agent, model, effort, reportedModel, reportedEffort string) control.ThreadInfo {
				t.Helper()
				sid, err := c.SwitchAgent(ctx, control.SwitchAgentRequest{ID: id, Key: key, Agent: agent, Model: model, Effort: effort})
				if err != nil {
					t.Fatal(err)
				}
				next := settled(agent, reportedModel, reportedEffort)
				spec, ok, err := host.ReadSpec(filepath.Join(r.root, "state", "sessions", strconv.FormatInt(sid, 10)))
				if err != nil || !ok || spec.Dir != first.Dir {
					t.Fatalf("replacement workspace: %+v, %v, %v; want original directory", spec, ok, err)
				}
				matches(next) // no row click or navigation after the first selection
				var same bool
				b.eval(`window.__agentSwitchDocument === true`, &same)
				if !same {
					t.Fatal("live switch navigated or reloaded the page")
				}
				return next
			}
			switchTo("switch-away", secondAgent, "second-requested-model", "low", "second-reported-model", "high")
			back := switchTo("switch-back", fake.Name, "back-model", "medium", "back-model", "medium")
			// Observe every DOM update across the outage: checking only the
			// final values could miss an old snapshot repaired by a later read.
			b.eval(fmt.Sprintf(`(() => {
				const want = JSON.stringify([%q, %q, %q]);
				window.__agentSwitchOldViews = [];
				window.__agentSwitchObserver = new MutationObserver(() => {
					const d = document.querySelector('.details [data-details="%d"]');
					const values = ['agent', 'model', 'effort'].map(key => d?.querySelector('[data-field="' + key + '"] dd')?.textContent ?? null);
					if (JSON.stringify(values) !== want) window.__agentSwitchOldViews.push(values);
				});
				window.__agentSwitchObserver.observe(document.querySelector('.details'), {subtree: true, childList: true, characterData: true});
			})()`, back.Agent, back.Model, back.Effort, id), nil)
			c.Close()
			stop()
			b.until("the disconnected stream", `document.querySelector('.live')?.dataset.live === 'off'`)
			b.call("Network.enable", map[string]any{})
			b.call("Network.emulateNetworkConditions", map[string]any{"offline": true, "latency": 0, "downloadThroughput": -1, "uploadThroughput": -1})
			// Count successful real JSON reads, without replacing their data.
			// A live mark alone appears before reconnect's list/history reads.
			b.eval(fmt.Sprintf(`(() => {
				const fetch = window.fetch.bind(window);
				window.__agentSwitchReads = {list: 0, history: 0};
				window.fetch = async (...args) => {
					const response = await fetch(...args);
					const url = new URL(args[0], location.href);
					const key = url.pathname === '/api/threads' ? 'list' :
						url.pathname === '/api/thread' && url.searchParams.get('thread') === '%d' && url.searchParams.get('events') === '20' ? 'history' : null;
					if (key && response.ok) {
						const json = response.json.bind(response);
						response.json = async () => {const value = await json(); window.__agentSwitchReads[key]++; return value;};
					}
					return response;
				};
			})()`, id), nil)
			runDaemon(t, r.root)
			c, err = wire.Dial(r.root)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			b.call("Network.emulateNetworkConditions", map[string]any{"offline": false, "latency": 0, "downloadThroughput": -1, "uploadThroughput": -1})
			b.until("the reconnected stream on the same page", `window.__agentSwitchDocument === true && document.querySelector('.live')?.dataset.live === 'on'`)
			b.until("reconnect's successful list and Details history reads", `window.__agentSwitchReads.list > 0 && window.__agentSwitchReads.history > 0`)
			b.eval(`new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve(true))))`, nil)
			matches(back)
			// A further real turn refreshes the page after it reads historical
			// session events on reconnect; neither old session may replace back.
			if err := c.Send(ctx, id, "after-reconnect", control.Input{Text: "reply current-session-marker"}, control.Refuse); err != nil {
				t.Fatal(err)
			}
			eventually(t, "the post-reconnect turn to end", 20*time.Second, func() bool {
				d, err := c.Thread(ctx, id, 0, 0)
				return err == nil && d.State == control.Idle && d.Turns > back.Turns
			})
			events := allEvents(t, c, id)
			b.until("the post-reconnect events to catch up", fmt.Sprintf(`Number(document.querySelector('.live')?.dataset.pos) >= %d`, events[len(events)-1].Pos))
			matches(settled(fake.Name, "back-model", "medium"))
			var oldViews [][]any
			b.eval(`window.__agentSwitchObserver.disconnect(); window.__agentSwitchOldViews`, &oldViews)
			if len(oldViews) != 0 {
				t.Fatalf("Details regressed during reconnect: %v", oldViews)
			}
		})
	}
}
