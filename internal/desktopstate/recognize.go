package desktopstate

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"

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
	s, err := nativehttp.OpenPrivateDir(r, "state", false)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer s.Close()
	d, err := nativehttp.OpenPrivateDir(s, "desktop", false)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer d.Close()
	f, err := nativehttp.OpenPrivateFile(d, "launcher.initialization", os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 128))
	if err != nil || string(b) != initializationMagic {
		return false, errors.New("desktop: unrecognized root was preserved")
	}
	state, err := Open(context.Background(), path)
	if err != nil {
		return false, err
	}
	defer state.Close()
	_, err = state.Read(context.Background())
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
