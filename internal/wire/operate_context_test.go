package wire

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"
)

func TestReviewAuthorityOperateRequestWriteCancellation(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()
	defer client.Close()
	o := &clientOp{conn: client, enc: json.NewEncoder(client), pending: map[uint64]chan response{}, done: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- o.request(ctx, "End", endArgs{}) }()
	select {
	case <-result:
	case <-time.After(200 * time.Millisecond):
		client.Close()
		<-result
		t.Fatal("request ignored expired context while peer stopped reading; End cannot reach its connection-close fallback")
	}
}
