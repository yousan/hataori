package main

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// apiValuesSeen holds, for each details field, the distinct values the API
// gave it during one poll of the panel, in the order they first came.
type apiValuesSeen map[string][]string

// add records one poll's API values.
func (s apiValuesSeen) add(want map[string]string) {
	for k, v := range want {
		if !slices.Contains(s[k], v) {
			s[k] = append(s[k], v)
		}
	}
}

// mismatchFacts says, for each field whose panel value in got differs from
// the API's last value in want, how many distinct values the API gave that
// field during the poll, and yes or no for whether the panel shows a value
// the API gave earlier: yes is a stale panel, no is a panel that shows none
// of the API's values. It prints no values: the failure already does.
func (s apiValuesSeen) mismatchFacts(got, want map[string]string) string {
	var fields []string
	for k, v := range want {
		if got[k] != v {
			fields = append(fields, k)
		}
	}
	sort.Strings(fields)
	var lines []string
	for _, k := range fields {
		earlier := "no"
		if slices.Contains(s[k], got[k]) {
			earlier = "yes"
		}
		lines = append(lines, fmt.Sprintf("%s: distinct API values during the poll: %d; panel shows an earlier API value: %s", k, len(s[k]), earlier))
	}
	return strings.Join(lines, "\n")
}
