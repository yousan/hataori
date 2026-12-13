//go:build linux || darwin

package workspace

import (
	"context"
	"os"
	"strconv"
	"syscall"
)

// TurnHead is one read of a local workspace's HEAD for a worker turn's
// progress fact (#1739). State is "known", "missing" or "failed"; Head is
// the commit object ID, set only when known; Reason says why it is not
// known. Root identifies the directory that was read, so that a workspace
// replaced at the same path is not taken for the same one; it is empty when
// no directory could be told.
type TurnHead struct {
	State  string
	Head   string
	Reason string
	Root   string
}

// The states of a TurnHead.
const (
	TurnHeadKnown   = string(progressHeadKnown)
	TurnHeadMissing = string(progressHeadMissing)
	TurnHeadFailed  = string(progressHeadFailed)
)

// turnHeadReplaced is the reason of a read during which the directory at the
// path changed.
const turnHeadReplaced = "workspace replaced during the read"

// ObserveTurnHead reads which commit the repository at the top of dir has
// checked out, as observeProgressHead does, and changes nothing. The
// directory at dir is identified before and after the read; when it is not
// the same directory both times, a HEAD that was read is not known.
func ObserveTurnHead(ctx context.Context, dir string) TurnHead {
	before := turnHeadRoot(ctx, dir)
	h := observeProgressHead(ctx, dir)
	out := TurnHead{State: string(h.State), Head: h.Head, Reason: h.Reason, Root: before}
	if h.State != progressHeadKnown {
		return out
	}
	if after := turnHeadRoot(ctx, dir); before == "" || after != before {
		return TurnHead{State: TurnHeadFailed, Reason: turnHeadReplaced}
	}
	return out
}

// turnHeadRoot identifies the directory at dir, symbolic links followed, by
// its device and inode; "" when it cannot be told in time. The stat runs
// apart, as the read does, so that a file system that stops answering does
// not hold the caller.
func turnHeadRoot(ctx context.Context, dir string) string {
	bounded, cancel := context.WithTimeout(ctx, progressHeadTimeout)
	defer cancel()
	got := make(chan string, 1)
	go func() {
		fi, err := os.Stat(dir)
		if err != nil || !fi.IsDir() {
			got <- ""
			return
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			got <- ""
			return
		}
		got <- strconv.FormatUint(uint64(st.Dev), 10) + ":" + strconv.FormatUint(st.Ino, 10)
	}()
	select {
	case <-bounded.Done():
		return ""
	case root := <-got:
		if bounded.Err() != nil {
			return ""
		}
		return root
	}
}
