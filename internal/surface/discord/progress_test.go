package discord

import "testing"

func TestProgressTextKeepsFencedCode(t *testing.T) {
	input := "Working\n\n```go\nfmt.Println(1)\n```\nNext\n~~~~\nraw\n~~~\nstill code\n~~~~\nDone"
	want := "-# Working\n-# \n```go\nfmt.Println(1)\n```\n-# Next\n~~~~\nraw\n~~~\nstill code\n~~~~\n-# Done"
	if got := new(Driver).ProgressText(input); got != want {
		t.Fatalf("%q, want %q", got, want)
	}
}
