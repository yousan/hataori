package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/supervisor"
	"github.com/yousan/hataori/internal/wire"
)

func TestMCPWaitsForDaemonRestart(t *testing.T) {
	t.Parallel()
	root, err := os.MkdirTemp("/tmp", "hmr-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	path := filepath.Join(root, wire.SocketFile)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var out, stderr bytes.Buffer
	result := make(chan int, 1)
	go func() {
		in := strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"list_threads\",\"arguments\":{}}}\n")
		result <- mcpMain(ctx, []string{"--root", root, "--scope", "test-scope"}, in, &out, &stderr, func(key string) string {
			if key == supervisor.TokenEnv {
				return "test-token"
			}
			return ""
		})
	}()
	select {
	case code := <-result:
		t.Fatalf("tool failed before restart: exit %d, %s, %s", code, &out, &stderr)
	case <-time.After(150 * time.Millisecond):
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(2 * time.Second))
		dec, enc := json.NewDecoder(conn), json.NewEncoder(conn)
		var h struct{ Token string }
		if dec.Decode(&h) != nil || h.Token != "test-token" {
			return
		}
		enc.Encode(map[string]string{"version": wire.Version})
		var req struct{ ID uint64 }
		if dec.Decode(&req) == nil {
			enc.Encode(map[string]any{"id": req.ID, "result": []any{}})
		}
	}()
	if code := <-result; code != 0 || strings.Contains(out.String(), `"isError":true`) || !strings.Contains(out.String(), `"result":`) {
		t.Fatalf("MCP after restart: exit %d, %s, %s", code, &out, &stderr)
	}
}
