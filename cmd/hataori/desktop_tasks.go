package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strconv"
	"strings"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/desktopsetup"
	"github.com/yousan/hataori/internal/desktopstate"
	"github.com/yousan/hataori/internal/wire"
)

const desktopLocalScope = "desktop.local"
const desktopLocalClient = "desktop"

type desktopDraft struct {
	Key        string           `json:"key"`
	Text       string           `json:"text"`
	Folder     string           `json:"folder"`
	Repository string           `json:"repository"`
	Thread     control.ThreadID `json:"thread,omitempty"`
	Attempt    string           `json:"attempt,omitempty"`
}

type desktopTaskRequest struct {
	Action     string           `json:"action"`
	Key        string           `json:"key,omitempty"`
	Text       string           `json:"text,omitempty"`
	Folder     string           `json:"folder,omitempty"`
	Repository string           `json:"repository,omitempty"`
	Path       string           `json:"path,omitempty"`   // accepted only from the trusted main-process picker
	Thread     control.ThreadID `json:"thread,omitempty"` // "open" only: the task whose folder the main process may open
}

func desktopTaskMain(ctx context.Context, root string, in io.Reader, out io.Writer) error {
	return desktopTaskRequestMain(ctx, root, in, out, func(root string) (control.API, func(), error) {
		c, err := wire.Dial(root)
		if err != nil {
			return nil, nil, err
		}
		return c, func() { c.Close() }, nil
	}, func() bool { return len(desktopAgents(exec.LookPath)) > 0 })
}

func desktopTaskRequestMain(ctx context.Context, root string, in io.Reader, out io.Writer, dial func(string) (control.API, func(), error), available func() bool) error {
	owned, err := desktopsetup.IsLocalRoot(root)
	if err == nil && !owned {
		owned, err = desktopstate.RecognizesRoot(root)
	}
	if err != nil || !owned {
		return errors.New("desktop: recognized app instance required")
	}
	var req desktopTaskRequest
	d := json.NewDecoder(io.LimitReader(in, 64<<10+1))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil {
		return errors.New("desktop: invalid task request")
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return errors.New("desktop: unexpected task request data")
	}
	s, err := desktopstate.Open(ctx, root)
	if err != nil {
		return err
	}
	defer s.Close()
	var draft desktopDraft
	err = s.LocalRecord(ctx, "draft", &draft)
	if errors.Is(err, sql.ErrNoRows) {
		draft.Key = desktopstate.NewLocalKey()
		err = s.PutLocalRecord(ctx, "draft", draft, false)
	}
	if err != nil {
		return err
	}
	result := map[string]any{}
	switch req.Action {
	case "load":
	case "new":
		draft = desktopDraft{Key: desktopstate.NewLocalKey()}
		if err := s.PutLocalRecord(ctx, "draft", draft, true); err != nil {
			return err
		}
	case "save":
		if req.Key != draft.Key || len(req.Text) > 32<<10 || strings.ContainsRune(req.Text, 0) || req.Folder != "" && !desktopstate.ValidLocalKey(req.Folder) || len(req.Repository) > 8192 {
			return errors.New("desktop: invalid draft")
		}
		if draft.Thread != 0 {
			return errors.New("desktop: accepted request retained; start a new draft to edit")
		}
		if draft.Text != req.Text || draft.Folder != req.Folder || draft.Repository != req.Repository {
			// An explicit edit creates a fresh execution identity. An uncertain
			// earlier attempt and its original workspace are always retained.
			draft.Attempt = ""
		}
		draft.Text, draft.Folder, draft.Repository = req.Text, req.Folder, req.Repository
		if err := s.PutLocalRecord(ctx, "draft", draft, true); err != nil {
			return err
		}
	case "choose":
		key, err := s.ChooseLocalFolder(ctx, req.Path)
		if err != nil {
			return err
		}
		result["folder"] = key
	case "open":
		// Resolved by task identity, never from a renderer path: only the task
		// the draft started, in the folder recorded for that very attempt, and
		// only while that folder is still the directory that was recorded. The
		// path goes to the main process, which does not pass it on.
		if req.Thread == 0 || draft.Thread != req.Thread || draft.Repository != "" || draft.Attempt == "" {
			return errors.New("desktop: no local folder is bound to this task")
		}
		p, err := s.VerifiedLocalWorkspace(ctx, draft.Attempt, draft.Folder)
		if err != nil {
			return err
		}
		result["path"] = p.Path
		// Preserve full-width identity across JSON without JavaScript rounding.
		// These fields stay in the trusted helper/main-process boundary.
		result["device"] = strconv.FormatUint(p.Device, 10)
		result["inode"] = strconv.FormatUint(p.Inode, 10)
	case "start":
		if req.Key != draft.Key || strings.TrimSpace(draft.Text) == "" {
			return errors.New("desktop: saved request required")
		}
		if !available() {
			result["status"] = "needs_agent"
			break
		}
		if draft.Thread != 0 {
			// Accepted input is never replayed. Continue in the ordinary task
			// screen, where retries/login and subsequent messages are explicit.
			result["status"] = "started"
			break
		}
		if draft.Attempt == "" {
			draft.Attempt = desktopstate.NewLocalKey()
			if err := s.PutLocalRecord(ctx, "draft", draft, true); err != nil {
				return err
			}
		}
		frozen := draft
		frozen.Key, frozen.Attempt = draft.Attempt, ""
		var prior desktopDraft
		if err := s.LocalRecord(ctx, "request:"+draft.Attempt, &prior); errors.Is(err, sql.ErrNoRows) {
			if err := s.PutLocalRecord(ctx, "request:"+draft.Attempt, frozen, false); err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else if prior != frozen {
			return errors.New("desktop: saved execution receipt mismatch; earlier attempt retained")
		}
		if draft.Repository == "" {
			if _, err := s.PrepareLocalWorkspace(ctx, draft.Attempt, draft.Folder); err != nil {
				return err
			}
		}
		api, closeAPI, err := dial(root)
		if err != nil {
			return err
		}
		defer closeAPI()
		id, startErr := api.Start(ctx, control.StartRequest{Machine: "local", Scope: desktopLocalScope, Key: draft.Attempt, Repo: draft.Repository, Input: control.Input{Text: draft.Text}})
		if id != 0 {
			draft.Thread = id
			if err := s.PutLocalRecord(ctx, "draft", draft, true); err != nil {
				return err
			}
		}
		result["status"] = "started"
		if startErr != nil {
			result["status"] = "execution_unavailable"
		} else if id == 0 {
			result["status"] = "execution_unavailable"
		}
	default:
		return errors.New("desktop: unsupported local action")
	}
	result["draft"] = draft
	return json.NewEncoder(out).Encode(result)
}
