package desktopstate

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestIntegrationRevisionPreservesStopAndWaitsForOldDaemon(t *testing.T) {
	ctx := context.Background()
	root := rootFixture(t)
	s, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := stagedFixture(t, s, "1.0.0")
	d.Intent = Stopped
	if err := s.Register(ctx, d); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(filepath.Join(root, "config"), 0700)
	config := []byte(`{"owner":"local"}`)
	os.WriteFile(filepath.Join(root, "config/hataori.json"), config, 0600)
	before, _ := s.Read(ctx)
	record := Integration{Client: "chat", Key: NewLocalKey(), ConfigSHA: Digest(config), Owner: "local", Account: "verified", Name: "Verified", Bot: "bot", Channel: "channel"}
	if err := s.CommitIntegration(ctx, record, "inert-test-token"); err != nil {
		t.Fatal(err)
	}
	after, err := s.Read(ctx)
	if err != nil || after.Intent != Stopped || after.Binary != before.Binary || after.Version != before.Version || after.Revision == "" {
		t.Fatal("Stop or selection changed", after, err)
	}
	if err := s.CommitIntegration(ctx, record, "replacement"); err == nil {
		t.Fatal("overwrote existing connection")
	}
	if err := s.SetIntent(ctx, Running); err != nil {
		t.Fatal(err)
	}
	var children []*heldChild
	c := Controller{Read: s.Read, Launch: func(context.Context, Selection) (Child, error) {
		child := &heldChild{done: make(chan struct{})}
		children = append(children, child)
		return child, nil
	}}
	if err := c.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	// A different confirmed revision triggers a joined daemon refresh.
	current, _ := s.Read(ctx)
	current.Revision = "new-confirmed-revision"
	c.Read = func(context.Context) (Selection, error) { return current, nil }
	c.Tick(ctx)
	c.Tick(ctx)
	if len(children) != 1 || children[0].stops != 1 {
		t.Fatal("new daemon started before old child joined")
	}
	current.Intent = Stopped
	close(children[0].done)
	c.Tick(ctx)
	if len(children) != 1 {
		t.Fatal("refresh cleared Stop")
	}
}
