package instance

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func TestSupervisorWorkersConfigScopeIsolation(t *testing.T) {
	maxInt := int(^uint(0) >> 1)
	data := fmt.Sprintf(`{"owner":"o","trigger":"!go","idle":"30m","scopes":[
		{"key":"positive","client":"chat","supervisor":{"workers":3}},
		{"key":"absent","client":"chat","supervisor":{}},
		{"key":"zero","client":"chat","supervisor":{"workers":0}},
		{"key":"none","client":"chat"},
		{"key":"other","client":"chat","supervisor":{"workers":7}},
		{"key":"maximum","client":"chat","supervisor":{"workers":%d}}
	]}`, maxInt)
	c, err := ParseConfig([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{3, 0, 0, -1, 7, maxInt} {
		sv := c.Scopes[i].Supervisor
		if want == -1 {
			if sv != nil {
				t.Errorf("scope %d acquired a supervisor: %+v", i, sv)
			}
			continue
		}
		if sv == nil {
			t.Fatalf("scope %d lost its supervisor", i)
		}
		if sv.Workers != want {
			t.Errorf("scope %d workers = %d, want %d", i, sv.Workers, want)
		}
		if sv.TurnsPerHour != DefaultTurnsPerHour || sv.ConversationsAtOnce != DefaultConversationsAtOnce || sv.Autonomy != AutonomyPropose {
			t.Errorf("scope %d changed unrelated defaults: %+v", i, sv)
		}
	}
}

func TestSupervisorWorkersConfigRefusals(t *testing.T) {
	overflow := strconv.FormatUint(uint64(^uint(0)>>1)+1, 10)
	for _, value := range []string{"-1", "1.5", "1.0", "1e0", overflow, "true", `"private-worker-value"`, `[]`, `{}`, "null"} {
		t.Run(value, func(t *testing.T) {
			data := `{"owner":"private-owner","trigger":"!go","idle":"30m","scopes":[
				{"key":"first","client":"chat","supervisor":{"workers":2}},
				{"key":"second","client":"chat","supervisor":{"instructions":"private-instructions","workers":` + value + `}}
			]}`
			_, err := ParseConfig([]byte(data))
			if err == nil {
				t.Fatal("accepted invalid workers")
			}
			msg := err.Error()
			if !strings.HasPrefix(msg, "config: ") || !strings.Contains(msg, `"scopes[1].supervisor.workers"`) || strings.ContainsAny(msg, "\r\n") {
				t.Errorf("error does not identify the scoped key on one line: %s", msg)
			}
			for _, private := range []string{"private-owner", "private-instructions", "private-worker-value"} {
				if strings.Contains(msg, private) {
					t.Errorf("error exposes configuration text: %s", msg)
				}
			}
		})
	}
}
