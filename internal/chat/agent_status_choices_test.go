package chat

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

const (
	choicesUnavailableEnglish  = "The list of agents this thread can switch to is unavailable."
	choicesUnavailableJapanese = "切り替え先のエージェント一覧は取得できません。"
)

func TestAgentStatusChoicesPropagatesCallerAndCurrentThread(t *testing.T) {
	for _, linked := range []bool{false, true} {
		t.Run(fmt.Sprint("linked=", linked), func(t *testing.T) {
			f := newFront(t, workspaces{}, func(fe *FrontEnd) {
				fe.ShowIn = map[string][]string{"c9": {channel}}
			})
			id, _ := f.started(t)
			conv := f.conv(id)
			if linked {
				conv = f.shownIn(t, id, "c9")
			}
			var readCaller control.Caller
			api := f.fe.API
			f.fe.API = func(c control.Caller) control.API { readCaller = c; return api(c) }
			calls := 0
			f.fe.AgentStatusChoices = func(_ context.Context, c control.Caller, current control.ThreadID) ([]string, error) {
				calls++
				want := control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpRead | control.OpStart}
				if current != id || !reflect.DeepEqual(c, want) {
					t.Errorf("choices caller/thread = %+v/%d, want %+v/%d", c, current, want, id)
				}
				c.May = control.OpRead
				if !reflect.DeepEqual(c, readCaller) {
					t.Errorf("choices identity differs from status read: %+v vs %+v", c, readCaller)
				}
				return []string{"zeta", "{{.agent}}", "代替", "zeta"}, nil
			}
			before := f.rowsOf(t)
			c := f.command(conv, fake.Person(owner), "choices", agentCommand)
			f.settled(t, conv)
			want := fmt.Sprintf("Thread #%d\nAgent: agent\nModel: the agent's default\nEffort: the agent's default\n\nAgents this thread can switch to:\n- zeta\n- {{.agent}}\n- 代替\n- zeta", id)
			if got := answersTo(f.driver, conv, c); len(got) != 1 || got[0] != want || calls != 1 {
				t.Fatalf("answer = %q, calls = %d; want %q, one call", got, calls, want)
			}
			if after := f.rowsOf(t); after != before {
				t.Fatal("choices command changed thread/session/input/event rows")
			}
		})
	}
}

func TestAgentStatusChoicesLanguageAndAvailability(t *testing.T) {
	for _, language := range []string{"en", "ja"} {
		for _, state := range []string{"list", "empty", "nil empty", "error", "missing"} {
			t.Run(language+"/"+state, func(t *testing.T) {
				f := newFront(t, workspaces{}, func(fe *FrontEnd) {
					fe.Language = "ja"
					fe.Scopes[channel] = Scope{Enabled: true, Language: language}
				})
				id := f.runningThread(t)
				calls := 0
				if state != "missing" {
					f.fe.AgentStatusChoices = func(context.Context, control.Caller, control.ThreadID) ([]string, error) {
						calls++
						if state == "error" {
							return []string{"must-not-leak"}, errors.New("private query details")
						}
						if state == "empty" {
							return []string{}, nil
						}
						if state == "nil empty" {
							return nil, nil
						}
						return []string{"{{.opaque}}"}, nil
					}
				}
				wantChoices := map[string]string{"en": choicesUnavailableEnglish, "ja": choicesUnavailableJapanese}[language]
				if state == "list" {
					wantChoices = map[string]string{"en": "Agents this thread can switch to:\n- {{.opaque}}", "ja": "このスレッドで切り替えられるエージェント:\n・{{.opaque}}"}[language]
				} else if state == "empty" || state == "nil empty" {
					wantChoices = map[string]string{"en": "There is no agent this thread can switch to.", "ja": "このスレッドで切り替えられるエージェントはありません。"}[language]
				}
				before, handed := f.rowsOf(t), fmt.Sprint(f.runner.handed())
				conv := f.conv(id)
				c := f.command(conv, fake.Person(owner), "availability", agentCommand)
				f.settled(t, conv)
				status := fmt.Sprintf("Thread #%d\nAgent: agent\nModel: the agent's default\nEffort: the agent's default", id)
				if language == "ja" {
					status = fmt.Sprintf("スレッド #%d\nエージェント: agent\nモデル: エージェントの既定値\n推論の強度: エージェントの既定値", id)
				}
				if got := answersTo(f.driver, conv, c); len(got) != 1 || got[0] != status+"\n\n"+wantChoices {
					t.Fatalf("answer = %q, want status plus %q", got, wantChoices)
				}
				wantCalls := 1
				if state == "missing" {
					wantCalls = 0
				}
				if calls != wantCalls || f.rowsOf(t) != before || fmt.Sprint(f.runner.handed()) != handed || len(f.runner.all()) != 1 {
					t.Fatal("query count or read-only running-turn boundary changed")
				}
			})
		}
	}
}

func TestAgentStatusChoicesNeverQueriesForNonOwnerOrOutsideWorker(t *testing.T) {
	f := newFront(t, workspaces{})
	id, _ := f.started(t)
	f.fe.AgentStatusChoices = func(context.Context, control.Caller, control.ThreadID) ([]string, error) {
		t.Fatal("choices queried for a non-owner or outside a worker")
		return nil, nil
	}
	for i, author := range []surface.Author{fake.Person(hook), fake.Person(outsider), fake.Person("guest"), fake.Webhook(hook)} {
		f.command(f.conv(id), author, fmt.Sprint("non-owner", i), agentCommand)
	}
	for i, conv := range []surface.Conversation{chanConv, {Channel: channel, Thread: "unknown"}} {
		f.command(conv, fake.Person(owner), fmt.Sprint("outside", i), agentCommand)
	}
	for _, kind := range []control.ThreadKind{control.KindSupervisor, control.KindConversation} {
		f.setKind(t, id, kind)
		f.command(f.conv(id), fake.Person(owner), string(kind), agentCommand)
	}
}
