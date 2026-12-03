package runner

import (
	"errors"
	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/holder"
	"testing"
)

func TestSubscriptionAnswerRetryRequiresSameLocalNoWriteProof(t *testing.T) {
	db := errors.New("resolution transaction failed")
	no := &holder.NotSent{Err: errors.New("frame rejected before RPC")}
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"local proof and failed resolution", &localMachineActionError{errors.Join(no, db)}, true},
		{"unrelated aggregate proof", errors.Join(&localMachineActionError{db}, no), false},
		{"transport proof alone", no, false},
		{"unknown write", errors.New("response lost after write"), false},
		{"database failure alone", db, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := localPreSendRefusal(tc.err); got != tc.want {
				t.Fatalf("retry permission=%v want=%v", got, tc.want)
			}
		})
	}
}

func TestSubscriptionAnswerRetryRejectsPartialBatchProof(t *testing.T) {
	proof := &localMachineActionError{&holder.NotSent{Err: errors.New("last effect rejected locally")}}
	one := agent.Actions{Reply: []agent.HookReply{{Call: "original"}}}
	if !localAnswerPreSendRefusal(one, proof) {
		t.Fatal("single rejected reply cannot be reconsidered")
	}
	for _, a := range []agent.Actions{
		{Reply: []agent.HookReply{{Call: "possibly written"}, {Call: "rejected"}}},
		{Write: [][]byte{[]byte("possibly written")}, Reply: one.Reply},
	} {
		if localAnswerPreSendRefusal(a, proof) {
			t.Fatal("last-effect refusal authorized replay of an earlier possibly-written effect")
		}
	}
}
