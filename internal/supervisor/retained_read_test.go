package supervisor

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func retainedReadFixture() []retainedReadSegment {
	clean := retainedReadSource{WakeOrigin{Thread: 1, Turn: 2}, WakeClean}
	outside := retainedReadSource{WakeOrigin{Thread: 1, Turn: 1}, WakeOutside}
	return []retainedReadSegment{
		{retainedReadOutput, "clean-marker", []retainedReadSource{clean}},
		{retainedReadTitle, "title-marker", []retainedReadSource{outside, clean}},
		{retainedReadOutput, "output-marker", []retainedReadSource{outside}},
		{retainedReadQuestion, "question-marker", []retainedReadSource{outside}},
		{retainedReadChoice, "choice-marker", []retainedReadSource{outside}},
		{retainedReadRequest, "request-marker", []retainedReadSource{outside}},
		{retainedReadOutcome, "outcome-marker", []retainedReadSource{outside}},
	}
}

func TestRetainedReadRecordsAllSourcesBeforeAnyMarker(t *testing.T) {
	in := retainedReadFixture()
	var recorded []retainedReadSource
	var want []retainedReadSource
	for _, s := range in[1:] {
		want = append(want, s.Sources...)
	}
	out, err := sequenceRetainedRead(context.Background(), in, func(_ context.Context, s retainedReadSource) error {
		recorded = append(recorded, s)
		return nil
	}, func(_ context.Context, s retainedReadSegment) (string, error) {
		if !reflect.DeepEqual(recorded, want) {
			t.Fatalf("renderer saw %q before all producers were recorded: %v", s.Text, recorded)
		}
		return s.Text, nil
	})
	if err != nil || len(out) != len(in) {
		t.Fatalf("read = %v, %v", out, err)
	}
	for i := range in {
		if out[i] != in[i].Text {
			t.Fatalf("lost marker %q", in[i].Text)
		}
	}
}

func TestRetainedReadRecordingFailureAndCancellationExposeNothing(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		for failAt := 1; failAt <= 7; failAt++ {
			ctx, stop := context.WithCancel(context.Background())
			calls, renders := 0, 0
			out, err := sequenceRetainedRead(ctx, retainedReadFixture(), func(context.Context, retainedReadSource) error {
				calls++
				if calls == failAt {
					if cancel {
						stop()
						return nil
					}
					return errors.New("uncertain durable record")
				}
				return nil
			}, func(_ context.Context, s retainedReadSegment) (string, error) {
				renders++
				return s.Text, nil
			})
			stop()
			if out != nil || err == nil || renders != 0 || calls != failAt {
				t.Fatalf("cancel=%v position=%d: out=%v err=%v record=%d render=%d", cancel, failAt, out, err, calls, renders)
			}
		}
	}
}

func TestRetainedReadInvalidProvenanceRefusesWholeBatch(t *testing.T) {
	for _, change := range []func([]retainedReadSegment){
		func(in []retainedReadSegment) { in[6].Sources = nil },
		func(in []retainedReadSegment) { in[6].Sources[0].Origin.Thread = 0 },
		func(in []retainedReadSegment) { in[6].Sources[0].Origin.Turn = 0 },
		func(in []retainedReadSegment) { in[6].Sources[0].Provenance = WakeProvenanceUnknown },
		func(in []retainedReadSegment) { in[6].Sources[0].Provenance = WakeProvenance(99) },
		func(in []retainedReadSegment) { in[0].Sources[0].Origin.Turn = 1 },
		func(in []retainedReadSegment) { in[6].Kind = "unknown" },
	} {
		in := retainedReadFixture()
		change(in)
		calls := 0
		out, err := sequenceRetainedRead(context.Background(), in, func(context.Context, retainedReadSource) error {
			calls++
			return nil
		}, func(context.Context, retainedReadSegment) (string, error) {
			calls++
			return "leak", nil
		})
		if out != nil || err == nil || calls != 0 {
			t.Fatalf("invalid provenance exposed text or recorded: %v %v %d", out, err, calls)
		}
	}
}

func TestRetainedReadReplacementAndCallbackMutationKeepProducer(t *testing.T) {
	in := retainedReadFixture()
	// The new clean turn in the same thread cannot relabel the old turn.
	var recorded []retainedReadSource
	out, err := sequenceRetainedRead(context.Background(), in, func(_ context.Context, source retainedReadSource) error {
		recorded = append(recorded, source)
		in[1].Text = "replacement-title"
		in[1].Sources[0] = retainedReadSource{WakeOrigin{Thread: 1, Turn: 99}, WakeClean}
		return nil
	}, func(_ context.Context, s retainedReadSegment) (string, error) {
		if s.Kind == retainedReadTitle && (s.Sources[0].Origin.Turn != 1 || s.Sources[0].Provenance != WakeOutside) {
			t.Fatalf("old producer was replaced: %+v", s)
		}
		return s.Text, nil
	})
	if err != nil || out[1] != "title-marker" || recorded[0].Origin.Turn != 1 {
		t.Fatalf("replacement affected retained read: %v %v %v", out, err, recorded)
	}
}

func TestRetainedReadCleanNeedsNoRecorderAndErrorsReturnNoText(t *testing.T) {
	in := retainedReadFixture()[:1]
	out, err := sequenceRetainedRead(context.Background(), in, nil, func(_ context.Context, s retainedReadSegment) (string, error) { return s.Text, nil })
	if err != nil || !reflect.DeepEqual(out, []string{"clean-marker"}) {
		t.Fatalf("clean read = %v %v", out, err)
	}
	out, err = sequenceRetainedRead(context.Background(), retainedReadFixture(), nil, func(_ context.Context, s retainedReadSegment) (string, error) {
		t.Fatal("missing recorder")
		return "", nil
	})
	if out != nil || err == nil {
		t.Fatal("outside text accepted without recorder")
	}
	ctx, cancel := context.WithCancel(context.Background())
	out, err = sequenceRetainedRead(ctx, in, nil, func(_ context.Context, s retainedReadSegment) (string, error) { cancel(); return s.Text, nil })
	if out != nil || err == nil {
		t.Fatal("cancelled renderer returned text")
	}
	out, err = sequenceRetainedRead(context.Background(), in, nil, func(_ context.Context, s retainedReadSegment) (string, error) { return s.Text, errors.New(s.Text) })
	if out != nil || err != errRetainedRead {
		t.Fatal("renderer failure returned text or leaked its error")
	}
	for _, cancelRender := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		calls := 0
		out, err = sequenceRetainedRead(ctx, append(in, in...), nil, func(_ context.Context, s retainedReadSegment) (string, error) {
			calls++
			if calls == 2 {
				if cancelRender {
					cancel()
				} else {
					return s.Text, errors.New("renderer failed after partial output")
				}
			}
			return s.Text, nil
		})
		cancel()
		if calls != 2 || out != nil || err != errRetainedRead {
			t.Fatalf("partial output escaped: cancel=%v calls=%d out=%v err=%v", cancelRender, calls, out, err)
		}
	}
}
