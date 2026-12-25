//go:build linux || darwin

package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"strings"
	"syscall"
)

// CheckReachable is nil when git can read the repository at address without
// asking anybody anything, as Maker's clone has to. It reads only the list of
// refs, and writes nothing itself; ssh may note the host's key, where the
// person's own ssh configuration has it do so without asking. Its error holds what git said, without a password
// that address has.
func CheckReachable(ctx context.Context, address string) error {
	if err := CheckAddress(address); err != nil {
		return err
	}
	cmd := gitCommand(ctx, "ls-remote", "--quiet", "--", address, "HEAD")
	// A session of its own has no terminal, so ssh cannot ask on it either;
	// the variables keep git and ssh from asking in a window.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = append(Maker{}.gitEnv(), "GIT_ASKPASS=", "SSH_ASKPASS_REQUIRE=never")
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = io.Discard, &stderr
	err := cmd.Run()
	switch {
	case err == nil:
		return nil
	case errors.Is(err, exec.ErrNotFound):
		return errors.New("git is not installed")
	case ctx.Err() != nil:
		return ctx.Err()
	}
	return fmt.Errorf("git: %s", redact(lastLines(stderr.String(), 3, err.Error())))
}

// Origin is the address of the "origin" remote of the git repository that dir
// is in, without a name and password in it; empty when there is none that an
// order could name.
func Origin(ctx context.Context, dir string) string {
	cmd := gitCommand(ctx, "-C", dir, "remote", "get-url", "origin")
	cmd.Env = Maker{}.gitEnv()
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	address := strings.TrimSpace(string(out))
	if HasCredentials(address) {
		u, err := url.Parse(address)
		if err != nil {
			return ""
		}
		u.User = nil
		address = u.String()
	}
	if CheckAddress(address) != nil {
		return ""
	}
	return address
}

// HasCredentials is whether address is a web address with a name, a password
// or a token in it (https://TOKEN@host/...).
func HasCredentials(address string) bool {
	u, err := url.Parse(address)
	if err != nil {
		return false
	}
	return u.User != nil && (u.Scheme == "https" || u.Scheme == "http")
}

// SSHHost is what ssh is given for address, user included; empty when git
// does not use ssh for it.
func SSHHost(address string) string {
	if u, err := url.Parse(address); err == nil && u.Scheme == "ssh" {
		host := u.Host
		if u.User != nil {
			host = u.User.Username() + "@" + host
		}
		if u.Port() != "" {
			return "ssh://" + host // the form in which ssh takes a port
		}
		return host
	}
	if !strings.Contains(address, "://") && scpLike.MatchString(address) {
		host, _, _ := strings.Cut(address, ":")
		return host
	}
	return ""
}
