// Package store keeps settings, targets, jobs and run history in SQLite.
// Documents may contain credentials and are therefore encrypted at rest.
package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // database driver

	"github.com/Seven64/stackarche/internal/model"
)

// Names of the document buckets.
const (
	Targets  = "targets"
	Jobs     = "jobs"
	Settings = "settings"
	Restart  = "restart" // containers that must be started again
)

const schema = `
CREATE TABLE IF NOT EXISTS docs (bucket TEXT, key TEXT, value BLOB NOT NULL, PRIMARY KEY (bucket, key));
CREATE TABLE IF NOT EXISTS runs (id TEXT PRIMARY KEY, created INTEGER NOT NULL, value TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS runs_created ON runs (created);
CREATE TABLE IF NOT EXISTS logs (run TEXT, seq INTEGER, value TEXT NOT NULL, PRIMARY KEY (run, seq));
`

// Store is the database of one StackArche installation.
type Store struct {
	db   *sql.DB
	aead cipher.AEAD
}

// Open opens or creates the database and its key file in dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	key, err := loadKey(filepath.Join(dir, "secret.key"))
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "stackarche.db")+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("open database: %w", err)
	}
	return &Store{db: db, aead: aead}, nil
}

func loadKey(path string) ([]byte, error) {
	key, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		return key, os.WriteFile(path, key, 0o600)
	}
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("%s is damaged", path)
	}
	return key, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) seal(bucket, key string, plain []byte) ([]byte, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return s.aead.Seal(nonce, nonce, plain, []byte(bucket+"/"+key)), nil
}

func (s *Store) open(bucket, key string, box []byte) ([]byte, error) {
	n := s.aead.NonceSize()
	if len(box) < n {
		return nil, errors.New("stored entry is damaged")
	}
	return s.aead.Open(nil, box[:n], box[n:], []byte(bucket+"/"+key))
}

// Put stores v encrypted.
func (s *Store) Put(bucket, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	box, err := s.seal(bucket, key, raw)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO docs VALUES (?,?,?) ON CONFLICT (bucket,key) DO UPDATE SET value=excluded.value`, bucket, key, box)
	return err
}

// Get loads a document; ok is false when it does not exist.
func (s *Store) Get(bucket, key string, v any) (ok bool, err error) {
	var box []byte
	err = s.db.QueryRow(`SELECT value FROM docs WHERE bucket=? AND key=?`, bucket, key).Scan(&box)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	raw, err := s.open(bucket, key, box)
	if err != nil {
		return false, fmt.Errorf("decrypt %s/%s: %w", bucket, key, err)
	}
	return true, json.Unmarshal(raw, v)
}

// Delete removes a document.
func (s *Store) Delete(bucket, key string) error {
	_, err := s.db.Exec(`DELETE FROM docs WHERE bucket=? AND key=?`, bucket, key)
	return err
}

// List loads all documents of a bucket ordered by key.
func List[T any](s *Store, bucket string) ([]T, error) {
	rows, err := s.db.Query(`SELECT key, value FROM docs WHERE bucket=? ORDER BY key`, bucket)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var key string
		var box []byte
		if err := rows.Scan(&key, &box); err != nil {
			return nil, err
		}
		raw, err := s.open(bucket, key, box)
		if err != nil {
			return nil, fmt.Errorf("decrypt %s/%s: %w", bucket, key, err)
		}
		var v T
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// GetSettings returns the saved settings or the defaults.
func (s *Store) GetSettings() (model.Settings, error) {
	v := model.DefaultSettings()
	_, err := s.Get(Settings, "global", &v)
	return v, err
}

// SaveRun inserts or updates a run.
func (s *Store) SaveRun(r model.Run) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO runs VALUES (?,?,?) ON CONFLICT (id) DO UPDATE SET value=excluded.value`, r.ID, r.CreatedAt.UnixNano(), string(raw))
	return err
}

// Runs returns the newest runs first.
func (s *Store) Runs(limit int) ([]model.Run, error) {
	rows, err := s.db.Query(`SELECT value FROM runs ORDER BY created DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Run{}
	for rows.Next() {
		var raw string
		var r model.Run
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Run returns one run.
func (s *Store) Run(id string) (r model.Run, ok bool, err error) {
	var raw string
	err = s.db.QueryRow(`SELECT value FROM runs WHERE id=?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	if err != nil {
		return r, false, err
	}
	return r, true, json.Unmarshal([]byte(raw), &r)
}

// PruneRuns deletes all but the newest keep runs with their logs.
func (s *Store) PruneRuns(keep int) error {
	if _, err := s.db.Exec(`DELETE FROM runs WHERE id NOT IN (SELECT id FROM runs ORDER BY created DESC LIMIT ?)`, keep); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM logs WHERE run NOT IN (SELECT id FROM runs)`)
	return err
}

// AddLog appends a log line.
func (s *Store) AddLog(run string, l model.LogLine) error {
	raw, err := json.Marshal(l)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO logs VALUES (?,?,?)`, run, l.Seq, string(raw))
	return err
}

// Logs returns the log lines of a run after the given sequence number.
func (s *Store) Logs(run string, after int) ([]model.LogLine, error) {
	rows, err := s.db.Query(`SELECT value FROM logs WHERE run=? AND seq>? ORDER BY seq`, run, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.LogLine{}
	for rows.Next() {
		var raw string
		var l model.LogLine
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &l); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
