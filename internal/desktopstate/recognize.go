package desktopstate

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"

	"github.com/yousan/hataori/internal/nativehttp"
)

// RecognizesRoot requires both the permanent launcher provenance and an actual
// validated registration. A status/stage command alone never adopts a root.
func RecognizesRoot(path string) (bool, error) {
	r, err := nativehttp.OpenPrivateRoot(path)
	if err != nil {
		return false, err
	}
	defer r.Close()
	if err := RefuseCollision(r.Name(), "state"); err != nil {
		return false, err
	}
	s, err := nativehttp.OpenPrivateDir(r, "state", false)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer s.Close()
	if err := RefuseCollision(s.Name(), "desktop"); err != nil {
		return false, err
	}
	d, err := nativehttp.OpenPrivateDir(s, "desktop", false)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer d.Close()
	if err := RefuseCollision(d.Name(), "launcher.initialization"); err != nil {
		return false, err
	}
	f, err := nativehttp.OpenPrivateFile(d, "launcher.initialization", os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 128))
	if err != nil || string(b) != initializationMagic && string(b) != legacyInitializationMagic {
		return false, errors.New("desktop: unrecognized root was preserved")
	}
	if err := RefuseCollision(d.Name(), "launcher.sqlite"); err != nil {
		return false, err
	}
	dbFile, err := nativehttp.OpenPrivateFile(d, "launcher.sqlite", os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var header [72]byte
	_, err = io.ReadFull(dbFile, header[:])
	dbFile.Close()
	if err != nil || string(header[:16]) != "SQLite format 3\x00" || binary.BigEndian.Uint32(header[68:]) != 0x48544453 {
		return false, errors.New("desktop: incomplete or unrelated registration was preserved")
	}
	// A fallback recognition is never a recovery operation. Do not create a
	// database, journal or WAL/SHM file in an unadopted root, even after a crash.
	for _, suffix := range []string{"-journal", "-wal", "-shm"} {
		name := "launcher.sqlite" + suffix
		if err := RefuseCollision(d.Name(), name); err != nil {
			return false, err
		}
		if _, err := d.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			return false, errors.New("desktop: registration recovery requires an already recognized app root")
		}
	}
	u := url.URL{Scheme: "file", Path: filepath.Join(d.Name(), "launcher.sqlite"), RawQuery: "mode=ro&immutable=1"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return false, err
	}
	defer db.Close()
	var selected Selection
	err = db.QueryRowContext(context.Background(), `SELECT intent,version,binary FROM desired WHERE id=1`).Scan(&selected.Intent, &selected.Version, &selected.Binary)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return validSelection(selected) == nil, nil
}
