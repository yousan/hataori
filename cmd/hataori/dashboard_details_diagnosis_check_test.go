package main

import "testing"

// mismatchFacts tells a stale panel from an API value that kept changing:
// per differing field, the count of distinct API values and whether the
// panel shows an earlier one. Matching fields are left out.
func TestDetailsMismatchFacts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		polls []map[string]string
		got   map[string]string
		want  string
	}{{
		name:  "the panel shows an earlier API value",
		polls: []map[string]string{{"terminal": "a", "state": "idle"}, {"terminal": "b", "state": "idle"}},
		got:   map[string]string{"terminal": "a", "state": "idle"},
		want:  "terminal: distinct API values during the poll: 2; panel shows an earlier API value: yes",
	}, {
		name:  "the API value changed and the panel shows none of them",
		polls: []map[string]string{{"terminal": "a", "state": "idle"}, {"terminal": "b", "state": "idle"}, {"terminal": "a", "state": "idle"}, {"terminal": "c", "state": "idle"}},
		got:   map[string]string{"terminal": "x", "state": "idle"},
		want:  "terminal: distinct API values during the poll: 3; panel shows an earlier API value: no",
	}, {
		name:  "one API value, different panel value",
		polls: []map[string]string{{"terminal": "a", "model": "m"}, {"terminal": "a", "model": "m"}},
		got:   map[string]string{"terminal": "—", "model": "n"},
		want: "model: distinct API values during the poll: 1; panel shows an earlier API value: no\n" +
			"terminal: distinct API values during the poll: 1; panel shows an earlier API value: no",
	}} {
		t.Run(tc.name, func(t *testing.T) {
			seen := apiValuesSeen{}
			for _, p := range tc.polls {
				seen.add(p)
			}
			if got := seen.mismatchFacts(tc.got, tc.polls[len(tc.polls)-1]); got != tc.want {
				t.Fatalf("mismatchFacts:\n got %s\nwant %s", got, tc.want)
			}
		})
	}
}
