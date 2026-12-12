package claudecode

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"syscall"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/agent"
)

// MCPTrustFile is an adapter-private launch file containing only a SHA-256
// fingerprint, never the configuration's commands, URLs or credentials.
const MCPTrustFile = "mcp-trust.sha256"

// trustedMCP gives the codec a check to repeat before every MCP key, using
// the fingerprint Launch recorded before the CLI started. A rebuilt codec
// cannot authorize a changed file by taking a fresh snapshot.
func trustedMCP(spec agent.Spec) func([]string) string {
	refuse := func([]string) string { return ".mcp.json is not trusted for this start" }
	if spec.TakenIn || spec.Confine != nil || spec.Dir == "" || !slices.Contains(spec.TrustFiles, ".mcp.json") {
		return refuse
	}
	data, info := readMCPFile(spec.Dir, ".mcp.json")
	top, ok := mcpObject(data)
	servers, serversOK := mcpObject(top["mcpServers"])
	if !ok || !serversOK || len(servers) == 0 {
		return func([]string) string {
			return "the trusted .mcp.json could not be read as an unambiguous MCP configuration"
		}
	}
	expected, _ := readMCPFile(spec.StateDir, MCPTrustFile)
	if len(expected) != sha256.Size*2 {
		return func([]string) string { return "a launch snapshot of the trusted .mcp.json is unavailable" }
	}
	if !bytes.Equal(expected, mcpFingerprint(data, info)) {
		return func([]string) string { return "the trusted .mcp.json is unreadable or changed since this start began" }
	}
	return func(names []string) string {
		now, current := readMCPFile(spec.Dir, ".mcp.json")
		if !bytes.Equal(expected, mcpFingerprint(now, current)) {
			return "the trusted .mcp.json is unreadable or changed since this start began"
		}
		for _, name := range names {
			if _, ok := servers[name]; !ok {
				return "the dialog names a server absent from the trusted .mcp.json"
			}
		}
		return ""
	}
}

func mcpFingerprint(data []byte, info os.FileInfo) []byte {
	if info == nil {
		return []byte{}
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return []byte{}
	}
	h := sha256.New()
	fmt.Fprintf(h, "%d:%d:%d:%d:%d:", stat.Dev, stat.Ino, info.Mode(), info.ModTime().UnixNano(), info.Size())
	h.Write(data)
	return []byte(fmt.Sprintf("%x", h.Sum(nil)))
}

// Only a bounded regular workspace file is read. Nonblocking/no-follow
// prevents a FIFO or symlink substituted for it from hanging or redirecting
// this authority check. The root keeps resolution within the workspace.
func readMCPFile(dir, name string) ([]byte, os.FileInfo) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil
	}
	defer root.Close()
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil
	}
	defer f.Close()
	info, err := f.Stat()
	const limit = 1 << 20
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit || info.Mode().Perm()&0444 == 0 {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	after, statErr := f.Stat()
	if err != nil || statErr != nil || len(data) > limit || int64(len(data)) != info.Size() ||
		info.Size() != after.Size() || info.Mode() != after.Mode() || !info.ModTime().Equal(after.ModTime()) {
		return nil, nil
	}
	return data, info
}

// Decode exact, unique keys: encoding/json's case-insensitive struct field
// matching and last-duplicate-wins behavior are unsuitable for authority.
func mcpObject(data []byte) (map[string]json.RawMessage, bool) {
	if !utf8.Valid(data) {
		return nil, false
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, false
	}
	out := map[string]json.RawMessage{}
	for d.More() {
		t, err := d.Token()
		name, ok := t.(string)
		if _, duplicate := out[name]; err != nil || !ok || duplicate {
			return nil, false
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil, false
		}
		out[name] = value
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') {
		return nil, false
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, false
	}
	return out, true
}
