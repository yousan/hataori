package runner

import (
	"errors"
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
