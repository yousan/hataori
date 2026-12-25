package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Help is asked for on standard output, one line per command; a use that is
// none gets it on standard error and keeps its exit code (#3054).
func TestHelp(t *testing.T) {
	for _, arg := range []string{"help", "-h", "--help"} {
		if code, out, errOut := cli(t, arg); code != 0 || out != usage+"\n" || errOut != "" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", arg, code, out, errOut)
		}
	}
	if code, out, errOut := cli(t); code != exitUsage || out != "" || errOut != usage+"\n" {
		t.Errorf("no arguments: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, out, errOut := cli(t, "strat"); code != exitUsage || out != "" || !strings.Contains(errOut, `no command "strat"`) || strings.Count(errOut, "\n") != 1 {
		t.Errorf("an unknown command: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	for l := range strings.Lines(usage) {
		if len(l) > 100 {
			t.Errorf("a line of the help is too long for a terminal: %q", l)
		}
	}
}

// Every command the command's documentation lists is in the help.
func TestHelpListsEveryCommand(t *testing.T) {
	b, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	doc, _, _ := strings.Cut(string(b), "\npackage main")
	found := regexp.MustCompile(`(?m)^//\thataori ([a-z-]+)`).FindAllStringSubmatch(doc, -1)
	if len(found) < 20 {
		t.Fatalf("only %d commands found in the documentation of main.go", len(found))
	}
	for _, m := range found {
		if !regexp.MustCompile(`(?m)^  ` + m[1] + `( |$)`).MatchString(usage) {
			t.Errorf("the help does not list %s", m[1])
		}
	}
}

// A command without an instance root says that this is what is missing, and
// how to give it.
func TestNoRootIsSaid(t *testing.T) {
	t.Setenv("HATAORI_ROOT", "")
	for _, args := range [][]string{{"run"}, {"threads"}, {"thread", "7"}, {"signin"}, {"plugin"}} {
		code, out, errOut := cli(t, args...)
		if code != exitUsage || out != "" || strings.Contains(errOut, "usage:") {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, out, errOut)
		}
		for _, want := range []string{args[0] + " needs the instance's root directory", `--root "`, `export HATAORI_ROOT="`, "hataori init"} {
			if !strings.Contains(errOut, want) {
				t.Errorf("%v: %q does not say %q", args, errOut, want)
			}
		}
	}
}
