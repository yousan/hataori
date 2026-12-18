package supervisor

import (
	"fmt"
	"testing"
)

// These are normalized policy tests, not agent/service-output parsing or store
// integration tests. Counts and ownership are explicit caller-supplied facts.
func TestReminderQuotaLimits(t *testing.T) {
	for _, max := range []int{0, 1, 2, 3, 4, 5} {
		for _, presence := range []reminderQuotaOwnThread{reminderQuotaOwnThreadAbsent, reminderQuotaOwnThreadPresent} {
			for open := 0; open <= max+1; open++ {
				for conversations := 0; conversations <= open; conversations++ {
					for _, owner := range []reminderQuotaOwner{reminderQuotaOwn, reminderQuotaConversation} {
						name := fmt.Sprintf("max=%d/presence=%d/open=%d/conversations=%d/owner=%d", max, presence, open, conversations, owner)
						t.Run(name, func(t *testing.T) {
							occupancy := reminderQuotaOccupancy{presence, true, open, conversations}
							// Independent post-insert specification: the new total and
							// conversation total must fit, with consistent caller ownership.
							want := open+1 <= max
							if presence == reminderQuotaOwnThreadAbsent {
								want = want && owner == reminderQuotaConversation
							} else if owner == reminderQuotaConversation {
								want = want && 2*(conversations+1) <= max
							}
							if err := checkReminderQuota(max, owner, occupancy); (err == nil) != want {
								t.Fatalf("admitted = %t (%v), want %t", err == nil, err, want)
							}
						})
					}
				}
			}
		}
	}
}

func TestReminderQuotaInvalidFacts(t *testing.T) {
	valid := reminderQuotaOccupancy{reminderQuotaOwnThreadPresent, true, 2, 1}
	tests := []struct {
		name      string
		max       int
		owner     reminderQuotaOwner
		occupancy reminderQuotaOccupancy
	}{
		{"negative limit", -1, reminderQuotaOwn, valid},
		{"missing all facts", 10, reminderQuotaOwnerUnknown, reminderQuotaOccupancy{}},
		{"unknown caller", 10, reminderQuotaOwnerUnknown, valid},
		{"invalid caller", 10, reminderQuotaOwner(255), valid},
		{"unknown presence", 10, reminderQuotaOwn, reminderQuotaOccupancy{reminderQuotaOwnThreadUnknown, true, 0, 0}},
		{"invalid presence", 10, reminderQuotaOwn, reminderQuotaOccupancy{reminderQuotaOwnThread(255), true, 0, 0}},
		{"missing empty counts", 10, reminderQuotaOwn, reminderQuotaOccupancy{reminderQuotaOwnThreadPresent, false, 0, 0}},
		{"missing populated counts", 10, reminderQuotaOwn, reminderQuotaOccupancy{reminderQuotaOwnThreadPresent, false, 2, 1}},
		{"negative open", 10, reminderQuotaOwn, reminderQuotaOccupancy{reminderQuotaOwnThreadPresent, true, -1, 0}},
		{"negative conversations", 10, reminderQuotaOwn, reminderQuotaOccupancy{reminderQuotaOwnThreadPresent, true, 1, -1}},
		{"both counts negative", 10, reminderQuotaOwn, reminderQuotaOccupancy{reminderQuotaOwnThreadPresent, true, -1, -1}},
		{"subset exceeds total", 10, reminderQuotaOwn, reminderQuotaOccupancy{reminderQuotaOwnThreadPresent, true, 1, 2}},
		{"own caller in absent scope", 10, reminderQuotaOwn, reminderQuotaOccupancy{reminderQuotaOwnThreadAbsent, true, 0, 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := checkReminderQuota(tt.max, tt.owner, tt.occupancy); err == nil {
				t.Fatal("incomplete or inconsistent facts admitted a reminder")
			}
		})
	}
}

func TestReminderQuotaAbsentOwnThreadRetainsOpenReminders(t *testing.T) {
	// Current absence does not erase reminders owned by the former own thread
	// or impose a conversation share. Only the shared total limits this caller.
	occupancy := reminderQuotaOccupancy{reminderQuotaOwnThreadAbsent, true, 2, 1}
	if err := checkReminderQuota(3, reminderQuotaConversation, occupancy); err != nil {
		t.Fatalf("shared capacity refused after own thread disappeared: %v", err)
	}
	occupancy.Open++
	occupancy.Conversations++
	if err := checkReminderQuota(3, reminderQuotaConversation, occupancy); err == nil {
		t.Fatal("former own-thread reminder was excluded from shared capacity")
	}
}

func TestReminderQuotaCompetingConversations(t *testing.T) {
	for _, tt := range []struct {
		name      string
		max       int
		occupancy reminderQuotaOccupancy
	}{
		{"final conversation slot", 5, reminderQuotaOccupancy{reminderQuotaOwnThreadPresent, true, 1, 1}},
		{"final shared slot with own thread", 4, reminderQuotaOccupancy{reminderQuotaOwnThreadPresent, true, 3, 1}},
		{"final shared slot without own thread", 3, reminderQuotaOccupancy{reminderQuotaOwnThreadAbsent, true, 2, 2}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before := tt.occupancy
			// A and B both fit the SAME snapshot: this check reserves nothing.
			for _, conversation := range []string{"A", "B"} {
				if err := checkReminderQuota(tt.max, reminderQuotaConversation, tt.occupancy); err != nil {
					t.Fatalf("conversation %s against initial snapshot: %v", conversation, err)
				}
			}
			if tt.occupancy != before {
				t.Fatal("a pure check mutated occupancy")
			}
			// Model the caller's serialized insert by A and authoritative recount.
			tt.occupancy.Open++
			tt.occupancy.Conversations++
			if err := checkReminderQuota(tt.max, reminderQuotaConversation, tt.occupancy); err == nil {
				t.Fatal("conversation B admitted after A consumed the final slot")
			}
		})
	}
}

func TestReminderQuotaOwnThreadHeadroom(t *testing.T) {
	occupancy := reminderQuotaOccupancy{reminderQuotaOwnThreadPresent, true, 2, 2}
	for occupancy.Open < 5 {
		if err := checkReminderQuota(5, reminderQuotaConversation, occupancy); err == nil {
			t.Fatal("conversations exceeded their combined floor(5/2) share")
		}
		if err := checkReminderQuota(5, reminderQuotaOwn, occupancy); err != nil {
			t.Fatalf("own thread cannot use remaining shared capacity: %v", err)
		}
		occupancy.Open++ // caller models inserting an own-thread reminder
	}
	if err := checkReminderQuota(5, reminderQuotaOwn, occupancy); err == nil {
		t.Fatal("own thread exceeded shared capacity")
	}
}

func TestReminderQuotaOpenUntilWakeAccepted(t *testing.T) {
	// One conversation reminder is open, carried by an unaccepted due wake.
	// Wake attachment/drop/retry does not change the caller's normalized counts.
	occupancy := reminderQuotaOccupancy{reminderQuotaOwnThreadPresent, true, 1, 1}
	for _, phase := range []string{"open", "due wake stored", "wake unaccepted", "wake dropped", "wake retried"} {
		t.Run(phase, func(t *testing.T) {
			if err := checkReminderQuota(2, reminderQuotaConversation, occupancy); err == nil {
				t.Fatal("unaccepted open reminder lost its conversation capacity")
			}
			if err := checkReminderQuota(1, reminderQuotaOwn, occupancy); err == nil {
				t.Fatal("unaccepted open reminder lost its shared capacity")
			}
		})
	}
	for _, terminalState := range []string{"given", "cancelled"} {
		t.Run(terminalState, func(t *testing.T) {
			// The caller excludes terminal reminders from BOTH open counts.
			occupancy := reminderQuotaOccupancy{reminderQuotaOwnThreadPresent, true, 0, 0}
			if err := checkReminderQuota(2, reminderQuotaConversation, occupancy); err != nil {
				t.Fatalf("terminal reminder still occupied capacity: %v", err)
			}
		})
	}
}

func TestReminderQuotaLargeCounts(t *testing.T) {
	// The policy must not add/multiply arbitrary caller counts and overflow.
	max := int(^uint(0) >> 1)
	occupancy := reminderQuotaOccupancy{reminderQuotaOwnThreadPresent, true, max - 1, max / 2}
	if err := checkReminderQuota(max, reminderQuotaConversation, occupancy); err == nil {
		t.Fatal("large conversation count bypassed its share")
	}
	if err := checkReminderQuota(max, reminderQuotaOwn, occupancy); err != nil {
		t.Fatalf("last shared slot refused: %v", err)
	}
	occupancy.Open = max
	if err := checkReminderQuota(max, reminderQuotaOwn, occupancy); err == nil {
		t.Fatal("large shared count bypassed its cap")
	}
}
