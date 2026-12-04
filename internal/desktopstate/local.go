package desktopstate

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"syscall"

	"github.com/yousan/hataori/internal/nativehttp"
)

var localKey = regexp.MustCompile(`^[0-9a-f]{32}$`)

func NewLocalKey() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func ValidLocalKey(key string) bool { return localKey.MatchString(key) }

// LocalRecord contains only app-owned draft/workspace metadata. The renderer
// never receives a generic record API; desktop commands use fixed namespaces.
func (s *State) LocalRecord(ctx context.Context, key string, out any) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS local_records (key TEXT PRIMARY KEY, body TEXT NOT NULL)`); err != nil {
		return err
	}
	var body []byte
	if err := s.db.QueryRowContext(ctx, `SELECT body FROM local_records WHERE key=?`, key).Scan(&body); err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

func (s *State) PutLocalRecord(ctx context.Context, key string, value any, replace bool) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS local_records (key TEXT PRIMARY KEY, body TEXT NOT NULL)`); err != nil {
		return err
	}
	body, err := json.Marshal(value)
	if err != nil || len(body) > 64<<10 {
		return errors.New("desktop: local record too large")
	}
	query := `INSERT INTO local_records(key,body) VALUES(?,?)`
	if replace {
		query += ` ON CONFLICT(key) DO UPDATE SET body=excluded.body`
	}
	_, err = s.db.ExecContext(ctx, query, key, string(body))
	return err
}

type LocalWorkspace struct {
	Path     string `json:"path"`
	Device   uint64 `json:"device"`
	Inode    uint64 `json:"inode"`
	External bool   `json:"external"`
	Folder   string `json:"folder,omitempty"`
}

func CheckLocalWorkspace(path string) (LocalWorkspace, error) {
	var proof LocalWorkspace
	if !filepath.IsAbs(path) {
		return proof, errors.New("desktop: absolute selected folder required")
	}
	r, err := nativehttp.OpenOwnerDirectory(path)
	if err != nil {
		return proof, err
	}
	defer r.Close()
	info, err := r.Stat(".")
	if err != nil {
		return proof, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return proof, errors.New("desktop: folder identity unavailable")
	}
	return LocalWorkspace{Path: r.Name(), Device: uint64(st.Dev), Inode: uint64(st.Ino), External: true}, nil
}

func (p LocalWorkspace) Verify() error {
	now, err := CheckLocalWorkspace(p.Path)
	if err != nil {
		return err
	}
	if now.Path != p.Path || now.Device != p.Device || now.Inode != p.Inode {
		return errors.New("desktop: selected workspace identity changed; existing data retained")
	}
	return nil
}

// ChooseLocalFolder records only the main process's explicit folder-picker
// result. It never reads, initializes, clones, renames or removes its contents.
func (s *State) ChooseLocalFolder(ctx context.Context, path string) (string, error) {
	p, err := CheckLocalWorkspace(path)
	if err != nil {
		return "", err
	}
	key := NewLocalKey()
	return key, s.PutLocalRecord(ctx, "folder:"+key, p, false)
}

func (s *State) PrepareLocalWorkspace(ctx context.Context, key, folder string) (LocalWorkspace, error) {
	var p LocalWorkspace
	if !ValidLocalKey(key) || folder != "" && !ValidLocalKey(folder) {
		return p, errors.New("desktop: invalid workspace receipt")
	}
	if err := s.LocalRecord(ctx, "workspace:"+key, &p); err == nil {
		if p.Folder != folder {
			return p, errors.New("desktop: workspace receipt does not match selected folder")
		}
		return p, p.Verify()
	} else if !errors.Is(err, sql.ErrNoRows) {
		return p, err
	}
	if folder != "" {
		if err := s.LocalRecord(ctx, "folder:"+folder, &p); err != nil {
			return p, err
		}
		if err := p.Verify(); err != nil {
			return p, err
		}
	} else {
		if err := RefuseCollision(s.desktop.Name(), "workspaces"); err != nil {
			return p, err
		}
		dir, err := nativehttp.OpenPrivateDir(s.desktop, "workspaces", true)
		if err != nil {
			return p, err
		}
		defer dir.Close()
		if err := RefuseCollision(dir.Name(), key); err != nil {
			return p, err
		}
		// An unrecorded existing directory is preserved, including after an
		// interrupted creation; no guessing, overwrite or cleanup is allowed.
		if err := dir.Mkdir(key, 0o700); err != nil {
			return p, err
		}
		p, err = CheckLocalWorkspace(filepath.Join(dir.Name(), key))
		if err != nil {
			return p, err
		}
		p.External = false
	}
	p.Folder = folder
	if err := s.PutLocalRecord(ctx, "workspace:"+key, p, false); err != nil {
		return p, err
	}
	return p, nil
}

// VerifiedLocalWorkspace returns the workspace recorded for an earlier
// PrepareLocalWorkspace(key, folder) when it is still the same directory. It
// creates, repairs and removes nothing: a missing record, another folder or a
// replaced directory is refused.
func (s *State) VerifiedLocalWorkspace(ctx context.Context, key, folder string) (LocalWorkspace, error) {
	var p LocalWorkspace
	if !ValidLocalKey(key) || folder != "" && !ValidLocalKey(folder) {
		return p, errors.New("desktop: invalid workspace receipt")
	}
	if err := s.LocalRecord(ctx, "workspace:"+key, &p); err != nil {
		return LocalWorkspace{}, err
	}
	if p.Folder != folder {
		return LocalWorkspace{}, errors.New("desktop: workspace receipt does not match selected folder")
	}
	if err := p.Verify(); err != nil {
		return LocalWorkspace{}, err
	}
	return p, nil
}

func (s *State) IsLocalWorkspace(ctx context.Context, path string) (bool, error) {
	var n int
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS local_records (key TEXT PRIMARY KEY, body TEXT NOT NULL)`); err != nil {
		return false, err
	}
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM local_records WHERE key LIKE 'workspace:%' AND json_extract(body,'$.path')=?`, path).Scan(&n)
	return n > 0, err
}
