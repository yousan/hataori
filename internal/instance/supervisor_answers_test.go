package instance

import (
	"fmt"
	"strings"
	"testing"
)

func TestSupervisorAnswerKeysRejectInvalidValues(t *testing.T) {
	for _, key := range []string{"require_mention", "require_mention_in_threads", "require_mention_in_own_threads", "ignore_other_mentions", "private_threads"} {
		for _, value := range []string{`"false"`, `0`, `null`} {
			t.Run(key+"/"+value, func(t *testing.T) {
				_, err := ParseConfig([]byte(fmt.Sprintf(`{"owner":"o","trigger":"!go","idle":"30m","scopes":[{"key":"c1","client":"chat","supervisor":{%q:%s}}]}`, key, value)))
				if err == nil || !strings.Contains(err.Error(), key) {
					t.Fatalf("invalid %s=%s: %v", key, value, err)
				}
			})
		}
	}
}

func TestSupervisorAnswerKeysAcceptBooleans(t *testing.T) {
	for _, key := range []string{"require_mention", "require_mention_in_threads", "require_mention_in_own_threads", "ignore_other_mentions", "private_threads"} {
		for _, value := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/%t", key, value), func(t *testing.T) {
				_, err := ParseConfig([]byte(fmt.Sprintf(`{"owner":"o","trigger":"!go","idle":"30m","scopes":[{"key":"c1","client":"chat","supervisor":{%q:%t}}]}`, key, value)))
				if err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestSupervisorAnswerDefaultsAndValues(t *testing.T) {
	for _, value := range []string{`{}`, `{"require_mention":false,"require_mention_in_threads":false,"require_mention_in_own_threads":true,"ignore_other_mentions":false,"private_threads":true}`} {
		c, err := ParseConfig([]byte(`{"owner":"o","trigger":"!go","idle":"30m","scopes":[{"key":"c1","client":"chat","supervisor":` + value + `}]}`))
		if err != nil {
			t.Fatal(err)
		}
		sv := c.Scopes[0].Supervisor
		defaults := value == `{}`
		if sv.RequireMention != defaults || sv.RequireMentionInThreads != defaults || sv.RequireMentionInOwnThreads == defaults || sv.IgnoreOtherMentions != defaults || sv.PrivateThreads == defaults {
			t.Fatalf("%s: %+v", value, sv)
		}
	}
}
