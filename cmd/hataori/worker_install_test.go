package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/worker"
	"github.com/yousan/hataori/internal/workerinstall"
	"github.com/yousan/hataori/internal/workerproto"
)

type workerReleaseFixture struct {
	prefix    string
	artifacts string
	manifest  string
	signature string
	trust     string
	key       ed25519.PrivateKey
	binary    []byte
}

func newWorkerReleaseFixture(t *testing.T) *workerReleaseFixture {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f := &workerReleaseFixture{prefix: filepath.Join(dir, "installed"), artifacts: filepath.Join(dir, "artifacts"), manifest: filepath.Join(dir, "release.json"), signature: filepath.Join(dir, "release.sig"), trust: filepath.Join(dir, "release.pub")}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f.key = key
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f.binary, err = os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(f.artifacts, 0o700); err != nil {
		t.Fatal(err)
	}
	p := workerPlatform()
	if err := os.WriteFile(filepath.Join(f.artifacts, "hataori-"+p.OS+"-"+p.Arch), f.binary, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.trust, key.Public().(ed25519.PublicKey), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *workerReleaseFixture) release(t *testing.T, version string) []string {
	t.Helper()
	h := sha256.Sum256(f.binary)
	m := workerinstall.Manifest{Format: 1, Version: version, Protocol: workerproto.Version, Artifacts: []workerinstall.Artifact{{Platform: workerPlatform(), SHA256: hex.EncodeToString(h[:]), Size: int64(len(f.binary))}}}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.manifest, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.signature, ed25519.Sign(f.key, b), 0o600); err != nil {
		t.Fatal(err)
	}
	return []string{"--prefix", f.prefix, "--manifest", f.manifest, "--signature", f.signature, "--trust-key", f.trust, "--artifacts", f.artifacts}
}

func (f *workerReleaseFixture) install(t *testing.T, version string) workerinstall.Result {
	t.Helper()
	return f.run(t, "install", version)
}

// run goes through the public command line, so a missing route fails.
func (f *workerReleaseFixture) run(t *testing.T, mode, version string) workerinstall.Result {
	t.Helper()
	var out, stderr bytes.Buffer
	if code := runCtx(context.Background(), append([]string{"worker", mode}, f.release(t, version)...), &out, &stderr); code != 0 {
		t.Fatalf("install: exit %d: %s", code, stderr.String())
	}
	var r workerinstall.Result
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || r.Version != version || r.Path == "" || r.DurabilityWarning != "" {
		t.Fatalf("install result: %s %v", out.String(), err)
	}
	return r
}

func TestWorkerInstallCommandIsExplicitAndOffline(t *testing.T) {
	f := newWorkerReleaseFixture(t)
	t.Setenv("HATAORI_ROOT", filepath.Join(t.TempDir(), "must-not-be-used"))
	var out, stderr bytes.Buffer
	if code := workerInstallMain(nil, &out, &stderr); code != exitUsage {
		t.Fatalf("missing flags: %d %s", code, stderr.String())
	}
	if _, err := os.Stat(f.prefix); !os.IsNotExist(err) {
		t.Fatal("missing flags touched prefix")
	}
	old := f.install(t, "v1")
	current := f.run(t, "upgrade", "v2")
	if old.Path == current.Path {
		t.Fatal("upgrade overwrote executable path")
	}
	for _, path := range []string{old.Path, current.Path} {
		b, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(b, f.binary) {
			t.Fatal("installed bytes changed")
		}
	}
	if _, err := os.Stat(os.Getenv("HATAORI_ROOT")); !os.IsNotExist(err) {
		t.Fatal("installer used ambient instance root")
	}
	args := []string{"--prefix", f.prefix, "--root", filepath.Join(t.TempDir(), "worker"), "--main", "main-A", "--installation", "worker-A", "--manager"}
	manager := "systemd-user"
	if workerPlatform().OS == "darwin" {
		manager = "launch-agent"
	}
	out.Reset()
	stderr.Reset()
	if code := runCtx(context.Background(), append([]string{"worker", "service-template"}, append(args, manager)...), &out, &stderr); code != 0 {
		t.Fatalf("template: %d %s", code, stderr.String())
	}
	if !bytes.Contains(out.Bytes(), []byte(old.Path)) && !bytes.Contains(out.Bytes(), []byte(current.Path)) {
		t.Fatal("service launcher is not a retained versioned path")
	}
	if code := runCtx(context.Background(), append([]string{"worker", "service-template"}, append(args, "auto")...), &out, &stderr); code == 0 {
		t.Fatal("implicitly chose a service manager")
	}
}

func TestWorkerInstallCommandRejectsMutableTrustSource(t *testing.T) {
	for _, name := range []string{"key", "parent"} {
		t.Run(name, func(t *testing.T) {
			f := newWorkerReleaseFixture(t)
			if name == "key" {
				if err := os.Chmod(f.trust, 0o666); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Chmod(filepath.Dir(f.trust), 0o777); err != nil {
				t.Fatal(err)
			}
			var out, stderr bytes.Buffer
			if code := workerInstallMain(f.release(t, "v1"), &out, &stderr); code == 0 {
				t.Fatal("mutable enrollment authority accepted")
			}
			if _, err := os.Stat(f.prefix); !os.IsNotExist(err) {
				t.Fatal("unsafe enrollment touched installation prefix")
			}
		})
	}
}

// A service manager starts run-selected from any retained version. It must
// replace itself with the selected binary, so the resident's own executable,
// which pins every future host and hook launch, is that versioned file. A
// service written before an upgrade to a new protocol major still starts it:
// the launcher speaks no protocol, and the resident negotiates with the main.
func TestWorkerRunSelectedStartsResidentFromSelectedVersion(t *testing.T) {
	for _, major := range []string{workerproto.Version, "99.0"} {
		t.Run("protocol_"+major, func(t *testing.T) { runSelectedAfterUpgrade(t, major) })
	}
}

func runSelectedAfterUpgrade(t *testing.T, protocol string) {
	f := newWorkerReleaseFixture(t)
	old := f.install(t, "v1")
	current := f.run(t, "upgrade", "v2")
	if protocol != workerproto.Version {
		// The new major's own installer replaces the selection; this
		// launcher's installer would refuse that manifest.
		m := workerinstall.Manifest{Format: 1, Version: "v3", Protocol: protocol, Artifacts: []workerinstall.Artifact{{Platform: workerPlatform(), SHA256: fmt.Sprintf("%x", sha256.Sum256(f.binary)), Size: int64(len(f.binary))}}}
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		current, err = workerinstall.Install(f.prefix, workerinstall.Request{Manifest: raw, Signature: ed25519.Sign(f.key, raw), Trusted: f.key.Public().(ed25519.PublicKey), Platform: workerPlatform(), Protocol: protocol, Binary: bytes.NewReader(f.binary)})
		if err != nil || current.Version != "v3" {
			t.Fatalf("cross-major install: %+v %v", current, err)
		}
	}
	// This build's service-template renders the new selection as well.
	manager := "systemd-user"
	if workerPlatform().OS == "darwin" {
		manager = "launch-agent"
	}
	var template, templateErr bytes.Buffer
	if code := runCtx(context.Background(), []string{"worker", "service-template", "--prefix", f.prefix, "--manager", manager, "--root", "/worker-root", "--main", "main-A", "--installation", "worker-A"}, &template, &templateErr); code != 0 || !bytes.Contains(template.Bytes(), []byte(current.Path)) {
		t.Fatalf("service template for %s: %d %s %s", current.Version, code, templateErr.String(), template.String())
	}
	root := filepath.Join(shortDir(t), "worker")
	binding, err := worker.Initialize(root, "main-A")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "config/worker.json"), []byte(`{"agents":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(old.Path, "worker", "run-selected", "--prefix", f.prefix, "--root", root, "--main", binding.Main, "--installation", binding.Worker)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	defer func() {
		cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			cmd.Process.Kill()
			<-done
		}
	}()
	line := make(chan []byte, 1)
	go func() {
		b, _ := bufio.NewReader(stdout).ReadBytes('\n')
		line <- b
	}()
	var listening map[string]string
	select {
	case b := <-line:
		if err := json.Unmarshal(b, &listening); err != nil {
			t.Fatalf("resident did not start: %q %v %s", b, err, stderr.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("resident did not start: %s", stderr.String())
	}
	want, err := filepath.EvalSymlinks(current.Path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := filepath.EvalSymlinks(listening["executable"])
	if err != nil || got != want || listening["protocol"] != workerproto.Version {
		t.Fatalf("resident runs %+v, selected %s: %v", listening, want, err)
	}
	if _, err := os.Stat(old.Path); err != nil {
		t.Fatal("launcher version removed")
	}
	t.Log("ran: run-selected from the retained v1 file exec'd the selected", current.Version, "file (manifest protocol", protocol+") as the resident; its executable pins future host launches")
}
