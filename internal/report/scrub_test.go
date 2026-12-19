package report

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/agent"
)

func TestScrubCapturedReasons(t *testing.T) {
	files, err := filepath.Glob("testdata/*.txt")
	if err != nil || len(files) < 3 {
		t.Fatalf("missing captures: %v", err)
	}
	for _, path := range files {
		t.Run(filepath.Base(path), func(t *testing.T) {
			in, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			got := Scrub(string(in))
			for _, secret := range []string{"/tmp/", "file://", "https://", "missing.git", "claude.ai", "codex-cli"} {
				if strings.Contains(got, secret) {
					t.Fatalf("retained %q in %q", secret, got)
				}
			}
			assertScrubbed(t, got)
		})
	}
	b, _ := os.ReadFile("testdata/confined-refusal.txt")
	if got := Scrub(string(b)); !strings.Contains(got, "confined launch refused") || !strings.Contains(got, "requires the verified CLI") {
		t.Fatalf("lost diagnostic: %q", got)
	}
}

func assertScrubbed(t *testing.T, s string) {
	t.Helper()
	for _, rule := range sensitive {
		if rule.re.MatchString(s) {
			t.Fatalf("sensitive pattern survives: %q", s)
		}
	}
	if utf8.RuneCountInString(s) > reasonLimit {
		t.Fatalf("oversized reason: %d", utf8.RuneCountInString(s))
	}
}

func TestScrubUntrustedText(t *testing.T) {
	// Adversarial inputs supplement the real captures; they are not captures.
	for _, in := range []string{
		`open /home/alice/a file/secret.txt: permission denied`,
		`C:\Users\Alice\secret.txt \\server\share\secret.txt`,
		`~/secret ~alice/secret $HOME/secret ${HOME}/secret %USERPROFILE%\secret`,
		`/home/alice /home/alice/a\ b ../../private.env relative/path.txt`,
		`https://user:password@private.example/a?q=secret#fragment github.com/private/repo`,
		`ssh://git@private.example:22/repo git@github.com:private/repo`,
		`alice@example.org alice+private@host.local 127.0.0.1 2001:db8::1 ::1 fe80::1%eth0`,
		`private.example.internal localhost buildserver secret-host`,
		`123456789012345 12345678901234567890 0123456789abcdef0123456789abcdef`,
		`AbCdEfGhIjKlMnOpQrStUvWxYz== eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ1c2VyIn0.sig`,
		`API_KEY=shortsecret shortpassword conversation-marker title-marker repo-marker`,
		"\x1b]8;;https://private.example\x07text\x1b]8;;\x07\n```\nconversation",
		`https%3A%2F%2Fsecret.example %2Fhome%2Falice \\u002fhome\\u002falice`,
		`ユーザーの秘密 会話文 ＨＯＭＥ／秘密`,
	} {
		got := Scrub(in)
		assertScrubbed(t, got)
		for _, word := range []string{"alice", "Alice", "secret", "private", "password", "123456", "AbCd", "conversation", "localhost", "buildserver", "ユーザー"} {
			if strings.Contains(got, word) {
				t.Fatalf("%q leaked from %q: %q", word, in, got)
			}
		}
	}
}

func TestScrubBound(t *testing.T) {
	in := strings.Repeat("permission denied /home/alice/file\n", 1000)
	got := Scrub(in)
	assertScrubbed(t, got)
	if cutGot := cut(strings.Repeat("界", 3000), reasonLimit); !strings.HasSuffix(cutGot, truncated) || utf8.RuneCountInString(cutGot) != reasonLimit {
		t.Fatalf("incorrect character bound: %q", cutGot)
	}
}

func TestScrubDiagnosticWordsInSecrets(t *testing.T) {
	for _, reason := range []string{
		"password=login", "API_KEY=crashed", "dial tcp: lookup runner: no such host",
		"prompt: blocked at start", "hostname: start", "user wrote: cannot resume",
		"my password is context canceled", "login\nsecret", "open <path>: permission denied\npassword=login",
	} {
		if got := Scrub(reason); got != "<redacted>" {
			t.Fatalf("sensitive context %q produced %q", reason, got)
		}
	}
}

func TestScrubConfinedVersionRefusal(t *testing.T) {
	b, err := os.ReadFile("testdata/confined-version-refusal.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := "confined launch refused: unverified CLI version: installed CLI <redacted>; requires the verified CLI <redacted>"
	if got := Scrub(string(b)); got != want {
		t.Fatalf("capture: got %q, want %q", got, want)
	}
	prefix := `resume: runner: codex: confined launch refused: `
	for _, in := range []string{
		prefix + `installed CLI "unrecognized output"; requires the verified CLI codex-cli 0.163.0`,
		prefix + `installed CLI "codex-cli 0.164.0"; requires the verified CLI codex-cli 0.163.0 and more text`,
		prefix + `installed CLI "codex-cli 0.164.0" extra; requires the verified CLI codex-cli 0.163.0`,
		prefix + `installed CLI "/home/alice/codex-cli 0.164.0"; requires the verified CLI codex-cli 0.163.0`,
		prefix + `installed CLI "https://private.example/x"; requires the verified CLI codex-cli 0.163.0`,
		prefix + `installed CLI "AbCdEfGhIjKlMnOpQrStUvWxYz== 0.164.0"; requires the verified CLI codex-cli 0.163.0`,
		prefix + `installed CLI "hunter2 0.164.0"; requires the verified CLI codex-cli 0.163.0`,
		prefix + `installed CLI "my password 0.164.0"; requires the verified CLI codex-cli 0.163.0`,
	} {
		if got := Scrub(in); got != "<redacted>" && !strings.HasPrefix(got, "<redacted> ") {
			t.Fatalf("%q was not redacted: %q", in, got)
		}
	}
}

// The capture must stay what the adapter's error type really produces.
func TestConfinedVersionCaptureMatchesErrorType(t *testing.T) {
	b, err := os.ReadFile("testdata/confined-version-refusal.txt")
	if err != nil {
		t.Fatal(err)
	}
	e := &agent.UnverifiedVersionError{Agent: "codex", Installed: "codex-cli 0.164.0", Verified: "codex-cli 0.163.0"}
	if got, want := strings.TrimSpace(string(b)), "resume: runner: "+e.Error(); got != want {
		t.Fatalf("capture %q differs from the error type's output %q", got, want)
	}
}
