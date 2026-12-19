// hataori-review-author reconciles only the review-author label of one PR.
// Run a reviewed build from a trusted owner context, never a candidate checkout.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/yousan/hataori/cmd/internal/reviewauthor"
)

func main() { os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr)) }

func run(ctx context.Context, args []string, out, stderr io.Writer) int {
	fs := flag.NewFlagSet("hataori-review-author", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	root := fs.String("root", "", "trusted instance root")
	thread := fs.Int64("thread", 0, "owner-selected thread")
	repo := fs.String("repo", "", "exact public owner/repository")
	pull := fs.Int("pull", 0, "exact pull request number")
	head := fs.String("head", "", "exact head SHA")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *root == "" || *thread <= 0 || *repo == "" || *pull <= 0 || *head == "" {
		fmt.Fprintln(stderr, "usage: hataori-review-author --root DIR --thread N --repo OWNER/REPO --pull N --head SHA")
		return 2
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	release, err := reviewauthor.Lock(*root)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer release()
	r, err := reviewauthor.Sync(ctx, reviewauthor.Request{Repository: *repo, Pull: *pull, Head: *head},
		func(ctx context.Context) (reviewauthor.Source, error) {
			return reviewauthor.ReadSource(ctx, *root, *thread)
		},
		func(ctx context.Context, s reviewauthor.Source) (reviewauthor.Checkout, error) {
			return reviewauthor.ReadCheckout(ctx, s, reviewauthor.RunCommand)
		},
		reviewauthor.GitHub{Run: reviewauthor.RunCommand})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if json.NewEncoder(out).Encode(r) != nil {
		return 1
	}
	return 0
}
