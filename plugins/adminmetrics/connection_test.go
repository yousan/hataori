package adminmetrics

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

func TestExistingControlConnectionAndGrantedThreadPayload(t *testing.T) {
	// Existing checked-in public protocol fixture, not a production response.
	fixture, e := os.ReadFile("../../internal/wire/testdata/protocol/4.6/response-Threads.json")
	if e != nil {
		t.Fatal(e)
	}
	a, b := net.Pipe()
	defer b.Close()
	done := make(chan error, 1)
	go func() {
		d := json.NewDecoder(b)
		var hello map[string]string
		if e := d.Decode(&hello); e != nil {
			done <- e
			return
		}
		if hello["token"] != "synthetic-token" {
			done <- fmt.Errorf("missing bound token")
			return
		}
		fmt.Fprintln(b, `{"version":"4.6"}`)
		fmt.Fprintln(b, `{"id":11,"op":"plugin_started","args":{"plugin":"admin-metrics","scopes":["fixture"],"operations":["Threads"]}}`)
		var m envelope
		seen := map[uint64]bool{}
		for range 2 {
			m = envelope{}
			if e := d.Decode(&m); e != nil {
				done <- e
				return
			}
			if seen[m.ID] || (m.ID != 11 && (m.ID != 1 || m.Op != "Threads")) || m.Error != nil {
				done <- fmt.Errorf("wrong lifecycle/call envelope")
				return
			}
			seen[m.ID] = true
		}
		if _, e := b.Write(fixture); e != nil {
			done <- e
			return
		}
		if e := d.Decode(&m); e != nil {
			done <- e
			return
		}
		fmt.Fprintln(b, `{"id":2,"error":{"code":"forbidden","message":"synthetic-secret diagnostic"}}`)
		fmt.Fprintln(b, `{"id":12,"op":"plugin_stopping","args":{"plugin":"admin-metrics"}}`)
		if e := d.Decode(&m); e != nil {
			done <- e
			return
		}
		if m.ID != 12 || m.Error != nil {
			done <- fmt.Errorf("stop response")
			return
		}
		done <- nil
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, e := connect(ctx, a, "synthetic-token")
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	scopes, e := c.GrantScopes(ctx)
	if e != nil || len(scopes) != 1 || scopes[0] != "fixture" {
		t.Fatal("lifecycle grant missing", e)
	}
	// Lifecycle requests and operation responses may cross in either order.
	rows, e := c.Threads(ctx, control.Filter{})
	if e != nil {
		t.Fatal(e)
	}
	if len(rows) == 0 {
		t.Fatal("fixture rows missing")
	}
	_, e = c.Threads(ctx, control.Filter{})
	if e == nil || strings.Contains(e.Error(), "synthetic-secret") {
		t.Fatalf("unsafe refusal %v", e)
	}
	select {
	case <-c.Done():
	case <-ctx.Done():
		t.Fatal("stopping did not disconnect")
	}
	if !c.Stopping() {
		t.Fatal("graceful stop not distinguished")
	}
	if e := <-done; e != nil {
		t.Fatal(e)
	}
}

func TestControlHandshakeRefusalDoesNotDiscloseToken(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	go func() {
		var v any
		json.NewDecoder(b).Decode(&v)
		fmt.Fprintln(b, `{"version":"4.6","error":"synthetic-token"}`)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, e := connect(ctx, a, "synthetic-token")
	if e == nil || strings.Contains(e.Error(), "synthetic-token") {
		t.Fatalf("bad refusal %v", e)
	}
}

func TestNullThreadsIsSuccessfulEmptyButMissingResultIsRefused(t *testing.T) {
	for _, payload := range []string{`{"id":1,"result":null}`, `{"id":1}`} {
		t.Run(payload, func(t *testing.T) {
			a, b := net.Pipe()
			defer b.Close()
			go func() {
				d := json.NewDecoder(b)
				var v any
				d.Decode(&v)
				fmt.Fprintln(b, `{"version":"4.6"}`)
				d.Decode(&v)
				fmt.Fprintln(b, payload)
			}()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			c, e := connect(ctx, a, "synthetic-token")
			if e != nil {
				t.Fatal(e)
			}
			defer c.Close()
			rows, e := c.Threads(ctx, control.Filter{})
			if strings.Contains(payload, "null") {
				if e != nil || len(rows) != 0 {
					t.Fatal("valid empty response refused", e)
				}
			} else if e == nil {
				t.Fatal("missing result accepted")
			}
		})
	}
}
