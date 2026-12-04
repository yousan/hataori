package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
)

const hostStatusInstruction = "Use host_status to read the local host's load, count of CPUs available to the daemon, available and total memory, available disk at the hataori root, and observation time. "

func (m *MCP) hostStatus(ctx context.Context, raw json.RawMessage) (string, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) != 0 {
		var args map[string]json.RawMessage
		if raw[0] != '{' || json.Unmarshal(raw, &args) != nil || len(args) != 0 {
			return "", errors.New("bad arguments: host_status accepts no arguments")
		}
	}
	api, err := m.connect()
	if err != nil {
		return "", err
	}
	r, err := api.HostStatus(ctx)
	if err != nil {
		return "", reason(err)
	}
	return hostStatusText(r), nil
}
