package claudecode

import (
	"slices"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

// An input refused before it reached the agent, such as a remote input larger
// than one chunk, leaves the tasks the last turn reported running, so the
// refusal's turn end reports them as every other turn end does (#2049).
func TestARefusedInputReportsTheTasksThatStillRun(t *testing.T) {
	const subagent = "ac9655e008ce5aebe"
	c := started(t)
	decodeFile(t, c, "11", "../2.1.331/"+failedTurn+"/hooks/11-Stop.json")
	a := c.RefuseInput([]string{"refused"}, agent.NotDelivered)
	if len(a.Events) != 1 || a.Events[0].Kind != agent.TurnEnded || a.Events[0].Input != "refused" || a.Events[0].Status != agent.Failed {
		t.Fatalf("refusal: %+v", a.Events)
	}
	if e := a.Events[0]; e.Background != 2 || !slices.Equal(e.Subagents, []string{subagent}) {
		t.Errorf("refusal background %d, subagents %v; want 2, [%s]", e.Background, e.Subagents, subagent)
	}
}
