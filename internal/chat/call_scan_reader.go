package chat

import (
	"context"
	"errors"

	"github.com/yousan/hataori/internal/surface"
)

// callScanOptions names a channel the caller has explicitly established as
// served. That fact alone never authorizes a page read.
type callScanOptions struct {
	Channel                 string
	Linked                  []surface.Conversation
	Threads, Messages, Page int
}

// Authorize must check current authority for this exact request on every call.
// Read callbacks must honor ctx and return normalized pages, not dispatch input.
// A successful authorization is not a lease; integration must enforce any
// service-side authority changes during a read as well.
type callScanCallbacks struct {
	Authorize    func(context.Context, callTraversalRead) error
	ListThreads  func(context.Context, string, surface.ThreadQuery) (surface.ThreadPage, error)
	ReadMessages func(context.Context, surface.Conversation, surface.MessageQuery) (surface.MessagePage, error)
}

// All references remain tentative. This result contains no message bodies,
// callback errors or dispatch authority. Checkpoint/live admission is separate.
type callScanResult struct {
	References callTraversalDelta
	Status     callTraversalStatus
}

func readCallScan(ctx context.Context, options callScanOptions, callbacks callScanCallbacks) (callScanResult, error) {
	if ctx == nil || options.Page < 1 || options.Page > 100 || callbacks.Authorize == nil ||
		callbacks.ListThreads == nil || callbacks.ReadMessages == nil {
		return callScanResult{}, errors.New("chat: invalid call scan inputs")
	}
	scan, err := newCallTraversal(options.Channel, options.Linked, options.Threads, options.Messages)
	if err != nil {
		return callScanResult{}, err
	}
	var result callScanResult
	finish := func() (callScanResult, error) {
		result.Status = scan.status
		if result.Status.Discard {
			result.References = callTraversalDelta{}
		}
		return result, nil
	}
	stop := func(reason string) {
		scan.status = callTraversalStatus{Unsearched: true, Discard: true, Reason: reason}
	}
	for {
		if ctx.Err() != nil {
			stop("cancelled")
			return finish()
		}
		read, ok := scan.next(options.Page)
		if !ok {
			return finish()
		}
		if err := callbacks.Authorize(ctx, read); err != nil {
			stop("authorization")
			return finish()
		}
		if ctx.Err() != nil {
			stop("cancelled")
			return finish()
		}
		var delta callTraversalDelta
		if read.Threads {
			page, err := callbacks.ListThreads(ctx, read.Conv.Channel, read.ThreadQuery)
			if err != nil {
				scan.readFailed()
				if ctx.Err() != nil {
					stop("cancelled")
				}
				return finish()
			}
			if ctx.Err() != nil {
				stop("cancelled")
				return finish()
			}
			delta = scan.threadPage(page)
		} else {
			page, err := callbacks.ReadMessages(ctx, read.Conv, read.MessageQuery)
			if err != nil {
				scan.readFailed()
				if ctx.Err() != nil {
					stop("cancelled")
				}
				return finish()
			}
			if ctx.Err() != nil {
				stop("cancelled")
				return finish()
			}
			delta = scan.messagePage(page)
		}
		result.References.Candidates = append(result.References.Candidates, delta.Candidates...)
		result.References.Messages = append(result.References.Messages, delta.Messages...)
		if scan.status.Discard {
			return finish()
		}
	}
}
