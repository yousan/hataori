package desktopstate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"

	"github.com/yousan/hataori/internal/desktopstate/tokenfile"
	"github.com/yousan/hataori/internal/nativehttp"
)

// Integration is an explicitly consented external identity, bound to the exact
// existing configuration. It is separate from local identity, drafts and intent.
type Integration struct {
	Client    string `json:"client"`
	Key       string `json:"key"`
	ConfigSHA string `json:"config_sha"`
	Owner     string `json:"owner"`
	Account   string `json:"account"`
	Name      string `json:"name"`
	Bot       string `json:"bot"`
	Channel   string `json:"channel"`
	TokenFile string `json:"token_file"`
	TokenSHA  string `json:"token_sha"`
}

var integrationClient = regexp.MustCompile(`^[a-z]{1,24}$`)

func Digest(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }

// ConfigSnapshot is read-only and takes no daemon lease. Only the recognized
// instance's private base configuration is read, never token files or logins.
func (s *State) ConfigSnapshot() ([]byte, error) {
	c, err := nativehttp.OpenPrivateDir(s.root, "config", false)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if err := RefuseCollision(c.Name(), "hataori.json"); err != nil {
		return nil, err
	}
	f, err := nativehttp.OpenPrivateFile(c, "hataori.json", os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
	if err != nil || len(data) > 1<<20 {
		return nil, errors.New("desktop: bounded private configuration required")
	}
	return data, nil
}

func (s *State) Integration(ctx context.Context, client string) (Integration, error) {
	var record Integration
	if !integrationClient.MatchString(client) {
		return record, errors.New("desktop: invalid integration")
	}
	err := s.LocalRecord(ctx, "integration:"+client, &record)
	return record, err
}

// CommitIntegration is insert-only. The token is created exclusively before
// the atomic record; an interrupted unreferenced file is retained, never reused.
// It never changes the base config, old credentials, drafts, selection or Stop.
func (s *State) CommitIntegration(ctx context.Context, record Integration, token string) error {
	if !integrationClient.MatchString(record.Client) || !ValidLocalKey(record.Key) || record.Owner == "" || record.Account == "" || len(token) < 1 || len(token) > 4096 {
		return errors.New("desktop: invalid confirmed integration")
	}
	data, err := s.ConfigSnapshot()
	if err != nil || Digest(data) != record.ConfigSHA {
		return errors.New("desktop: base configuration changed; confirmation refused")
	}
	if _, err := s.Integration(ctx, record.Client); !errors.Is(err, sql.ErrNoRows) {
		return errors.New("desktop: existing integration retained")
	}
	c, err := nativehttp.OpenPrivateDir(s.root, "config", false)
	if err != nil {
		return err
	}
	defer c.Close()
	record.TokenFile = tokenfile.Prefix + record.Key + ".token"
	record.TokenSHA = Digest([]byte(token))
	if err := RefuseCollision(c.Name(), record.TokenFile); err != nil {
		return err
	}
	f, err := nativehttp.OpenPrivateFile(c, record.TokenFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, token)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	// Recheck the binding immediately before publishing the association.
	data, err = s.ConfigSnapshot()
	if err != nil || Digest(data) != record.ConfigSHA {
		return errors.New("desktop: base configuration changed; token retained without authority")
	}
	return s.PutLocalRecord(ctx, "integration:"+record.Client, record, false)
}

func (s *State) CheckIntegration(record Integration) error {
	if !integrationClient.MatchString(record.Client) || !ValidLocalKey(record.Key) || record.TokenFile != tokenfile.Prefix+record.Key+".token" {
		return errors.New("desktop: invalid integration receipt")
	}
	data, err := s.ConfigSnapshot()
	if err != nil || Digest(data) != record.ConfigSHA {
		return errors.New("desktop: integration configuration binding changed")
	}
	c, err := nativehttp.OpenPrivateDir(s.root, "config", false)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := RefuseCollision(c.Name(), record.TokenFile); err != nil {
		return err
	}
	f, err := nativehttp.OpenPrivateFile(c, record.TokenFile, os.O_RDONLY)
	if err != nil {
		return err
	}
	defer f.Close()
	token, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(token) > 4096 || Digest(token) != record.TokenSHA {
		return errors.New("desktop: integration token binding changed")
	}
	return nil
}

func (s *State) integrationRevision(ctx context.Context) (string, error) {
	var body string
	// Read does not create an integration table merely to poll the launcher.
	err := s.db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name='local_records'`).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT body FROM local_records WHERE key LIKE 'integration:%' ORDER BY key`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var records []json.RawMessage
	for rows.Next() {
		if err := rows.Scan(&body); err != nil {
			return "", err
		}
		records = append(records, json.RawMessage(body))
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if len(records) == 0 {
		return "", nil
	}
	data, err := json.Marshal(records)
	return Digest(data), err
}
