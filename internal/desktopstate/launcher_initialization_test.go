package desktopstate

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Damage only independently created scratch files. Keep the original stopped
// database alongside them, so refusal must also preserve its only saved copy.
func TestEstablishedLauncherDatabaseCannotBeReinitialized(t *testing.T) {
	for _, damage := range []string{"missing", "empty", "unidentified header"} {
		t.Run(damage, func(t *testing.T) {
			ctx, root := context.Background(), rootFixture(t)
			s, err := Open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			selection := stagedFixture(t, s, "1.0.0")
			selection.Intent = Stopped
			if err := s.Register(ctx, selection); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(root, "state/desktop/launcher.sqlite")
			original, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(name, name+".retained"); err != nil {
				t.Fatal(err)
			}
			var damaged []byte
			if damage == "unidentified header" {
				damaged = append([]byte(nil), original...)
				clear(damaged[68:72])
			}
			if damage != "missing" {
				if err := os.WriteFile(name, damaged, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if reopened, err := Open(ctx, root); err == nil {
				reopened.Close()
				t.Error("damaged established launcher state was accepted")
			}
			if damage == "missing" {
				if _, err := os.Lstat(name); !os.IsNotExist(err) {
					t.Errorf("missing established database was recreated: %v", err)
				}
			} else if got, err := os.ReadFile(name); err != nil || !bytes.Equal(got, damaged) {
				t.Error("damaged established database was modified", err)
			}
			if got, err := os.ReadFile(name + ".retained"); err != nil || !bytes.Equal(got, original) {
				t.Error("saved stopped database was modified", err)
			}
		})
	}
}

func TestLegacyLauncherReservationCannotAuthorizeReinitialization(t *testing.T) {
	for _, exists := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing", true: "empty"}[exists], func(t *testing.T) {
			root := rootFixture(t)
			dir := filepath.Join(root, "state/desktop")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			const legacy = "hataori desktop launcher initialization v1\n"
			marker := filepath.Join(dir, "launcher.initialization")
			if err := os.WriteFile(marker, []byte(legacy), 0o600); err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(dir, "launcher.sqlite")
			if exists {
				if err := os.WriteFile(name, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if s, err := Open(context.Background(), root); err == nil {
				s.Close()
				t.Error("ambiguous legacy reservation initialized a database")
			}
			if got, err := os.ReadFile(marker); err != nil || string(got) != legacy {
				t.Error("legacy reservation changed", err)
			}
			if exists {
				if info, err := os.Lstat(name); err != nil || info.Size() != 0 {
					t.Error("ambiguous legacy database changed", err)
				}
			} else if _, err := os.Lstat(name); !os.IsNotExist(err) {
				t.Error("ambiguous legacy database was recreated", err)
			}
		})
	}
}

func TestIntactLegacyLauncherRetainsStopAndGainsCompletion(t *testing.T) {
	ctx, root := context.Background(), rootFixture(t)
	s, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	selection := stagedFixture(t, s, "1.0.0")
	selection.Intent = Stopped
	if err := s.Register(ctx, selection); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "state/desktop")
	complete := filepath.Join(dir, "launcher.initialized")
	if err := os.Rename(complete, complete+".retained"); err != nil {
		t.Fatal(err)
	}
	const legacy = "hataori desktop launcher initialization v1\n"
	if err := os.WriteFile(filepath.Join(dir, "launcher.initialization"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	if ok, err := RecognizesRoot(root); err != nil || !ok {
		t.Fatal("intact legacy registration was not recognized", ok, err)
	}
	s, err = Open(ctx, root)
	if err != nil {
		t.Fatal("intact legacy state was refused", err)
	}
	defer s.Close()
	if got, err := s.Read(ctx); err != nil || got != selection {
		t.Fatalf("legacy Stop or selection changed: %+v, %v", got, err)
	}
	if data, err := os.ReadFile(complete); err != nil || string(data) != initializationMagic {
		t.Fatal("legacy state did not gain completion provenance", err)
	}
}

func TestLauncherCompletionMarkerRefusesUnsafeProvenance(t *testing.T) {
	for _, kind := range []string{"unknown", "symlink", "hardlink", "writable", "alias"} {
		t.Run(kind, func(t *testing.T) {
			ctx, root := context.Background(), rootFixture(t)
			s, err := Open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(root, "state/desktop")
			marker := filepath.Join(dir, "launcher.initialized")
			if err := os.Rename(marker, marker+".retained"); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "unknown":
				err = os.WriteFile(marker, []byte("unknown private work"), 0o600)
			case "symlink":
				err = os.Symlink(marker+".retained", marker)
			case "hardlink":
				err = os.Link(marker+".retained", marker)
			case "writable":
				err = os.WriteFile(marker, []byte(initializationMagic), 0o600)
				if err == nil {
					err = os.Chmod(marker, 0o622)
				}
			case "alias":
				err = os.WriteFile(filepath.Join(dir, "LAUNCHER.INITIALIZED"), []byte(initializationMagic), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if s, err := Open(ctx, root); err == nil {
				s.Close()
				t.Error("unsafe completion provenance was accepted")
			}
			if data, err := os.ReadFile(marker + ".retained"); err != nil || string(data) != initializationMagic {
				t.Error("retained completion marker changed", err)
			}
		})
	}
}
