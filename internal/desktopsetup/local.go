package desktopsetup

import (
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/yousan/hataori/internal/desktopstate"
	"github.com/yousan/hataori/internal/nativehttp"
)

const localMagic = "hataori local desktop instance v1\n"
const localMarker = "desktop.local"

// LocalRoot creates an exclusive app default or recognizes its own prior
// provenance. Existing unrelated configurations are never adopted/repaired.
func LocalRoot(path string) (*os.Root, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	parent, err := CreateRoot(filepath.Dir(abs))
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	if err := desktopstate.RefuseCollision(parent.Name(), filepath.Base(abs)); err != nil {
		return nil, err
	}
	err = parent.Mkdir(filepath.Base(abs), 0o700)
	fresh := err == nil
	if err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	r, err := nativehttp.OpenPrivateRoot(abs)
	if err != nil {
		return nil, err
	}
	if fresh {
		f, err := nativehttp.OpenPrivateFile(r, localMarker, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if err == nil {
			_, err = io.WriteString(f, localMagic)
			if err == nil {
				err = f.Sync()
			}
			f.Close()
		}
		if err != nil {
			r.Close()
			return nil, err
		}
		return r, nil
	}
	ok, err := IsLocalRoot(abs)
	if err == nil && !ok {
		ok, err = desktopstate.RecognizesRoot(abs)
	}
	if err != nil || !ok {
		r.Close()
		return nil, errors.New("desktop: unrelated existing root was preserved")
	}
	return r, nil
}

func IsLocalRoot(path string) (bool, error) {
	r, err := nativehttp.OpenPrivateRoot(path)
	if err != nil {
		return false, err
	}
	defer r.Close()
	if err := desktopstate.RefuseCollision(r.Name(), localMarker); err != nil {
		return false, err
	}
	f, err := nativehttp.OpenPrivateFile(r, localMarker, os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 128))
	if err != nil || string(b) != localMagic {
		return false, errors.New("desktop: invalid local provenance was preserved")
	}
	return true, nil
}

// CommitLocal writes only a missing configuration under the daemon's existing
// root lock. It creates no service token or login registration.
func (s *Setup) CommitLocal(config []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.info.Existing {
		return nil
	}
	if s.validate(config) != nil {
		return errors.New("desktop: invalid local defaults")
	}
	return s.writeNew("hataori.json", config)
}

// HasConfig validates an existing configuration without taking the daemon's
// lease. Reopening a running app must not compete with its daemon for that lock.
func HasConfig(path string, validate Validate) (bool, error) {
	r, err := nativehttp.OpenPrivateRoot(path)
	if err != nil {
		return false, err
	}
	defer r.Close()
	c, err := nativehttp.OpenPrivateDir(r, "config", false)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer c.Close()
	if err := desktopstate.RefuseCollision(c.Name(), "hataori.json"); err != nil {
		return false, err
	}
	f, err := nativehttp.OpenPrivateFile(c, "hataori.json", os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1024*1024+1))
	if err != nil || len(b) > 1024*1024 || validate(b) != nil {
		return false, errors.New("desktop: invalid existing configuration was preserved")
	}
	return true, nil
}
