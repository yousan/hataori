package runner

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/host"
)

// scriptCodec answers each hook line with the next scripted Actions and
// records the screen it is given.
type scriptCodec struct {
	agent.Codec
	script []agent.Actions
	screen bytes.Buffer
}

func (c *scriptCodec) Decode(src agent.Source, line []byte) agent.Actions {
	if src == agent.Screen {
		c.screen.Write(line)
		return agent.Actions{}
	}
	a := c.script[0]
	c.script = c.script[1:]
	return a
}

// heldTerminal makes dir the state directory of a tmux-held window whose
// terminal log holds log from position start on.
func heldTerminal(t *testing.T, start, log string) string {
	t.Helper()
	dir := t.TempDir()
	for name, data := range map[string]string{HeldFile: `{"Holder":"tmux","Ref":"x"}`, host.TerminalLog: log, host.StartFile: start} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A watch asked for after Open (#2051) is given the terminal from where it
// stands when asked, not from where an earlier watch ended.
func TestResumedScreenStartsAtTheTerminalEnd(t *testing.T) {
	dir := heldTerminal(t, "10", "earlier")
	c := &scriptCodec{script: []agent.Actions{{WatchScreen: true}}}
	lv := &live{dir: dir, codec: c, seenTo: 3}
	r := &Runner{}
	b := batch{screenOffset: lv.seenTo}
	r.decode(lv, &b, agent.Hook, []byte("{}"))
	if !lv.screen || b.screenOffset != 17 {
		t.Fatalf("watch %v from %d, want from the end 17", lv.screen, b.screenOffset)
	}
	if len(b.actions) != 1 || b.actions[0].WatchScreen {
		t.Fatalf("the request is carried on to act: %+v", b.actions)
	}
	f, err := os.OpenFile(filepath.Join(dir, host.TerminalLog), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("later")
	f.Close()
	r.watchScreen(lv, &b)
	if got := c.screen.String(); got != "later" || b.screenOffset != 22 {
		t.Fatalf("given %q up to %d, want only what came after the request", got, b.screenOffset)
	}
}

// A later input pasted from Input or Tick asks for the screen through do,
// not through decode (#2051). The watch resumes from the terminal's end
// before the keys go to the agent's holder, so the screen their Enter
// makes the agent draw is given to the codec, and nothing before it.
func TestPastedInputResumesTheScreenBeforeItsKeys(t *testing.T) {
	dir := heldTerminal(t, "10", "earlier")
	c := &scriptCodec{}
	lv := &live{dir: dir, codec: c, seenTo: 3}
	r := &Runner{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	tried := false
	a := agent.Actions{
		WatchScreen: true,
		Keys:        []agent.Part{{Paste: "a\u202eb"}},
		// No host answers in dir: the keys fail at the hand-over, which
		// is where they would have gone to the agent.
		KeysFailed: func(bool) {
			tried = true
			if !lv.screen || lv.seenTo != 17 {
				t.Errorf("at the hand-over: watch %v from %d, want from the end 17", lv.screen, lv.seenTo)
			}
		},
	}
	r.do(lv, a)
	if !tried {
		t.Fatal("the keys were not handed over")
	}
	f, err := os.OpenFile(filepath.Join(dir, host.TerminalLog), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("later")
	f.Close()
	b := batch{screenOffset: lv.seenTo}
	r.watchScreen(lv, &b)
	if got := c.screen.String(); got != "later" || b.screenOffset != 22 {
		t.Fatalf("given %q up to %d, want only what came after the request", got, b.screenOffset)
	}
}

// do ignores the request, as decode does, for a session on another
// machine, one taken in, and one whose host does not tell where its
// terminal ends.
func TestPastedInputScreenRequestIgnoredWithoutALocalStream(t *testing.T) {
	for _, kind := range []string{"remote", "taken-in", "no-host"} {
		t.Run(kind, func(t *testing.T) {
			dir := heldTerminal(t, "0", "x")
			lv := &live{dir: dir, codec: &scriptCodec{}, seenTo: 3}
			switch kind {
			case "remote":
				lv.remote = true
			case "taken-in":
				lv.taken = &takenIn{}
			case "no-host":
				lv.dir = t.TempDir() // neither held nor a host's socket
			}
			r := &Runner{Poll: 1, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
			// No keys: what is checked is the request, not a transport.
			if err := r.do(lv, agent.Actions{WatchScreen: true}); err != nil {
				t.Fatal(err)
			}
			if lv.screen || lv.seenTo != 3 {
				t.Fatalf("watch %v from %d", lv.screen, lv.seenTo)
			}
		})
	}
}

// The watch ends with a StopScreen that comes after the request in the
// same batch, and stays ended: act gets no request to start it again.
func TestScreenRequestThenStopInOneBatch(t *testing.T) {
	dir := heldTerminal(t, "0", "x")
	lv := &live{dir: dir, codec: &scriptCodec{script: []agent.Actions{{WatchScreen: true}, {StopScreen: true}}}}
	r := &Runner{}
	var b batch
	r.decode(lv, &b, agent.Hook, []byte("{}"))
	r.decode(lv, &b, agent.Hook, []byte("{}"))
	if lv.screen {
		t.Fatal("the screen is watched after the codec ended the watch")
	}
	for _, a := range b.actions {
		if a.WatchScreen {
			t.Fatalf("act would start the ended watch again: %+v", b.actions)
		}
	}
}

// A session on another machine, one taken in, and one whose host does not
// tell where its terminal ends get no resumed watch: the codec's request
// is ignored, the screen offset kept, and the codec given nothing.
func TestScreenRequestIgnoredWithoutALocalStream(t *testing.T) {
	for _, kind := range []string{"remote", "taken-in", "no-host"} {
		t.Run(kind, func(t *testing.T) {
			dir := heldTerminal(t, "0", "x")
			lv := &live{dir: dir, codec: &scriptCodec{script: []agent.Actions{{WatchScreen: true}}}, seenTo: 3}
			switch kind {
			case "remote":
				lv.remote = true
			case "taken-in":
				lv.taken = &takenIn{}
			case "no-host":
				lv.dir = t.TempDir() // neither held nor a host's socket
			}
			r := &Runner{Poll: 1}
			b := batch{screenOffset: lv.seenTo}
			r.decode(lv, &b, agent.Hook, []byte("{}"))
			if lv.screen || b.screenOffset != 3 || len(b.actions) != 1 || b.actions[0].WatchScreen {
				t.Fatalf("watch %v from %d, actions %+v", lv.screen, b.screenOffset, b.actions)
			}
			if _, ok := r.resumeScreen(lv); ok {
				t.Fatal("resumed")
			}
		})
	}
}
