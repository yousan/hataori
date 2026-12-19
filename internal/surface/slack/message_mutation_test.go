package slack

import (
	"bytes"
	"context"
	"errors"
	"log"
	"log/slog"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// All results below are normalized evidence, not Slack payloads.

var mutationRef = surface.MessageRef{Conv: surface.Conversation{Channel: "channel", Thread: "thread"}, ID: "message"}

type mutationRecorder struct {
	calls []messageMutationRequest
	reply func(context.Context, messageMutationRequest) (messageMutationResult, error)
}

func (r *mutationRecorder) call(ctx context.Context, req messageMutationRequest) (messageMutationResult, error) {
	r.calls = append(r.calls, req)
	return r.reply(ctx, req)
}

func confirm(state messageMutationState) func(context.Context, messageMutationRequest) (messageMutationResult, error) {
	return func(_ context.Context, req messageMutationRequest) (messageMutationResult, error) {
		return messageMutationResult{op: req.op, ref: req.ref, state: state}, nil
	}
}

func TestMutateMessageConfirmedSuccess(t *testing.T) {
	const text = "  *new* text\n<@person> `verbatim`  "
	for _, req := range []messageMutationRequest{
		{op: messageEdit, ref: mutationRef, text: text},
		{op: messageEdit, ref: surface.MessageRef{Conv: surface.Conversation{Channel: "channel"}, ID: "message"}, text: text},
		{op: messageDelete, ref: mutationRef},
	} {
		r := &mutationRecorder{reply: confirm(messageMutationApplied)}
		if err := mutateMessage(context.Background(), req, r.call); err != nil {
			t.Fatalf("op %d: %v", req.op, err)
		}
		if len(r.calls) != 1 || r.calls[0] != req {
			t.Fatalf("op %d: callback got %+v, want exactly %+v", req.op, r.calls, req)
		}
	}
}

func TestMutateMessageAlreadyGone(t *testing.T) {
	r := &mutationRecorder{reply: confirm(messageMutationGone)}
	if err := mutateMessage(context.Background(), messageMutationRequest{op: messageDelete, ref: mutationRef}, r.call); err != nil {
		t.Fatalf("deleting a message already gone: %v", err)
	}
	err := mutateMessage(context.Background(), messageMutationRequest{op: messageEdit, ref: mutationRef, text: "x"}, r.call)
	if !errors.Is(err, surface.ErrGone) {
		t.Fatalf("editing a message already gone = %v, want ErrGone", err)
	}
	if len(r.calls) != 2 {
		t.Fatalf("calls = %d, want one per mutation", len(r.calls))
	}
}

func TestMutateMessageRejectsMismatchedResult(t *testing.T) {
	other := func(change func(*messageMutationResult)) func(context.Context, messageMutationRequest) (messageMutationResult, error) {
		return func(_ context.Context, req messageMutationRequest) (messageMutationResult, error) {
			result := messageMutationResult{op: req.op, ref: req.ref}
			change(&result)
			return result, nil
		}
	}
	changes := map[string]func(*messageMutationResult){
		"channel":   func(r *messageMutationResult) { r.ref.Conv.Channel = "other-channel" },
		"thread":    func(r *messageMutationResult) { r.ref.Conv.Thread = "other-thread" },
		"no-thread": func(r *messageMutationResult) { r.ref.Conv.Thread = "" },
		"message":   func(r *messageMutationResult) { r.ref.ID = "other-message" },
		"no-ref":    func(r *messageMutationResult) { r.ref = surface.MessageRef{} },
		"op": func(r *messageMutationResult) {
			if r.op == messageEdit {
				r.op = messageDelete
			} else {
				r.op = messageEdit
			}
		},
		"unknown-op": func(r *messageMutationResult) { r.op = messageMutationUnknown },
	}
	for name, change := range changes {
		for _, state := range []messageMutationState{messageMutationApplied, messageMutationGone} {
			for _, req := range []messageMutationRequest{
				{op: messageEdit, ref: mutationRef, text: "x"},
				{op: messageDelete, ref: mutationRef},
			} {
				r := &mutationRecorder{reply: other(func(res *messageMutationResult) { res.state = state; change(res) })}
				err := mutateMessage(context.Background(), req, r.call)
				if !errors.Is(err, errMessageMutationMismatch) || errors.Is(err, surface.ErrGone) {
					t.Errorf("%s, op %d, state %d: err = %v, want a mismatch", name, req.op, state, err)
				}
				if len(r.calls) != 1 {
					t.Errorf("%s: calls = %d, want 1", name, len(r.calls))
				}
			}
		}
	}
}

func TestMutateMessageUncertainIsNotSuccess(t *testing.T) {
	for _, state := range []messageMutationState{messageMutationUncertain, 99} {
		for _, req := range []messageMutationRequest{
			{op: messageEdit, ref: mutationRef, text: "x"},
			{op: messageDelete, ref: mutationRef},
		} {
			r := &mutationRecorder{reply: confirm(state)}
			err := mutateMessage(context.Background(), req, r.call)
			if !errors.Is(err, errMessageMutationUncertain) || errors.Is(err, surface.ErrGone) {
				t.Errorf("op %d, state %d: err = %v, want uncertain", req.op, state, err)
			}
			if len(r.calls) != 1 {
				t.Errorf("op %d, state %d: calls = %d, want 1", req.op, state, len(r.calls))
			}
		}
	}
}

func TestMutateMessageCallbackErrorIsFailure(t *testing.T) {
	failure := errors.New("callback failed")
	for _, state := range []messageMutationState{messageMutationApplied, messageMutationGone, messageMutationUncertain} {
		for _, req := range []messageMutationRequest{
			{op: messageEdit, ref: mutationRef, text: "x"},
			{op: messageDelete, ref: mutationRef},
		} {
			r := &mutationRecorder{reply: func(_ context.Context, req messageMutationRequest) (messageMutationResult, error) {
				return messageMutationResult{op: req.op, ref: req.ref, state: state}, failure
			}}
			if err := mutateMessage(context.Background(), req, r.call); err != failure {
				t.Errorf("op %d, state %d: err = %v, want the callback's error", req.op, state, err)
			}
			if len(r.calls) != 1 {
				t.Errorf("op %d, state %d: calls = %d, want 1", req.op, state, len(r.calls))
			}
		}
	}
}

func TestMutateMessageCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := &mutationRecorder{reply: confirm(messageMutationApplied)}
	for _, req := range []messageMutationRequest{
		{op: messageEdit, ref: mutationRef, text: "x"},
		{op: messageDelete, ref: mutationRef},
	} {
		if err := mutateMessage(ctx, req, r.call); !errors.Is(err, context.Canceled) {
			t.Errorf("op %d: err = %v, want context.Canceled", req.op, err)
		}
	}
	if len(r.calls) != 0 {
		t.Fatalf("callback ran %d times after cancellation", len(r.calls))
	}

	// Canceled while the callback runs: its error is the outcome, not success.
	ctx, cancel = context.WithCancel(context.Background())
	r = &mutationRecorder{}
	r.reply = func(got context.Context, req messageMutationRequest) (messageMutationResult, error) {
		cancel()
		if got.Err() == nil {
			t.Error("the callback's context does not carry the caller's cancellation")
		}
		return messageMutationResult{op: req.op, ref: req.ref, state: messageMutationGone}, got.Err()
	}
	if err := mutateMessage(ctx, messageMutationRequest{op: messageDelete, ref: mutationRef}, r.call); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if len(r.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(r.calls))
	}
}

func TestMutateMessageInvalidInputMakesNoCall(t *testing.T) {
	for name, req := range map[string]messageMutationRequest{
		"empty reference":  {op: messageDelete},
		"empty channel":    {op: messageDelete, ref: surface.MessageRef{Conv: surface.Conversation{Thread: "thread"}, ID: "message"}},
		"empty message":    {op: messageEdit, ref: surface.MessageRef{Conv: mutationRef.Conv}, text: "x"},
		"unknown op":       {op: messageMutationUnknown, ref: mutationRef},
		"undefined op":     {op: 99, ref: mutationRef, text: "x"},
		"delete with text": {op: messageDelete, ref: mutationRef, text: "x"},
	} {
		r := &mutationRecorder{reply: confirm(messageMutationApplied)}
		if err := mutateMessage(context.Background(), req, r.call); !errors.Is(err, errMessageMutationInvalid) {
			t.Errorf("%s: err = %v, want invalid", name, err)
		}
		if len(r.calls) != 0 {
			t.Errorf("%s: callback ran", name)
		}
	}
	if err := mutateMessage(context.Background(), messageMutationRequest{op: messageDelete, ref: mutationRef}, nil); !errors.Is(err, errMessageMutationInvalid) {
		t.Fatalf("nil callback: err = %v, want invalid", err)
	}
}

// The helper writes nothing to the logs and puts no result data into the
// errors it makes; a callback's own error is passed back as it is.
func TestMutateMessageDoesNotLogOrEchoResults(t *testing.T) {
	var logged bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logged)
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))

	const marker = "provider-text-marker"
	replies := []func(context.Context, messageMutationRequest) (messageMutationResult, error){
		func(_ context.Context, req messageMutationRequest) (messageMutationResult, error) {
			return messageMutationResult{op: req.op, ref: surface.MessageRef{Conv: req.ref.Conv, ID: marker}, state: messageMutationApplied}, nil
		},
		func(_ context.Context, req messageMutationRequest) (messageMutationResult, error) {
			return messageMutationResult{op: req.op, ref: req.ref, state: messageMutationGone}, nil
		},
		func(_ context.Context, req messageMutationRequest) (messageMutationResult, error) {
			return messageMutationResult{op: req.op, ref: req.ref}, nil
		},
		func(_ context.Context, req messageMutationRequest) (messageMutationResult, error) {
			return messageMutationResult{}, errors.New(marker)
		},
	}
	for i, reply := range replies {
		r := &mutationRecorder{reply: reply}
		err := mutateMessage(context.Background(), messageMutationRequest{op: messageEdit, ref: mutationRef, text: marker + "-text"}, r.call)
		if err == nil {
			t.Fatalf("reply %d: no error", i)
		}
		if i < 3 && strings.Contains(err.Error(), marker) {
			t.Errorf("reply %d: error %q echoes service data", i, err)
		}
	}
	if logged.Len() != 0 {
		t.Fatalf("helper logged: %q", logged.String())
	}
}
