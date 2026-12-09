package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

// sessionStore keeps sessions in SQLite so they survive restarts and updates.
// Only a SHA-256 hash of each token is stored: the file cannot be used to log
// in. Tokens are 32 random bytes, so a fast hash is enough for them.
type sessionStore struct {
	db *sql.DB
}

// credentialIterations is the PBKDF2 work factor for the stored credential
// check. Tests lower it.
var credentialIterations = 600_000

func openSessionStore(path string) (*sessionStore, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create session store directory: %w", err)
	}
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, fmt.Errorf("open session store: %w", err)
	}
	// One connection serializes writes, avoiding "database is locked".
	db.SetMaxOpenConns(1)

	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS sessions (
			token_hash TEXT PRIMARY KEY,
			created_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL
		);
		CREATE TABLE IF NOT EXISTS meta (
			key   TEXT PRIMARY KEY,
			value BLOB NOT NULL
		);`)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("create session store schema: %w", err)
	}
	return &sessionStore{db: db}, nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *sessionStore) add(token string, created, expires time.Time) error {
	_, err := s.db.Exec(`INSERT INTO sessions (token_hash, created_at, expires_at) VALUES (?, ?, ?)`,
		hashToken(token), created.Unix(), expires.Unix())
	return err
}

// expiry returns when the session for token expires, and false if there is none.
func (s *sessionStore) expiry(token string) (time.Time, bool, error) {
	var unix int64
	err := s.db.QueryRow(`SELECT expires_at FROM sessions WHERE token_hash = ?`, hashToken(token)).Scan(&unix)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return time.Unix(unix, 0), true, nil
}

func (s *sessionStore) extend(token string, expires time.Time) error {
	_, err := s.db.Exec(`UPDATE sessions SET expires_at = ? WHERE token_hash = ?`, expires.Unix(), hashToken(token))
	return err
}

func (s *sessionStore) remove(token string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token_hash = ?`, hashToken(token))
	return err
}

func (s *sessionStore) removeExpired(now time.Time) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE expires_at <= ?`, now.Unix())
	return err
}

// checkCredentials compares the configured credentials with those the stored
// sessions were created under. When they differ (or on first use) it removes
// every session and records the new credentials, so changing the username or
// password signs everyone out. It returns how many sessions it removed.
//
// The credentials are stored as a salted PBKDF2 hash, never as they are.
func (s *sessionStore) checkCredentials(username, password string) (int64, error) {
	secret := username + "\x00" + password

	var stored []byte
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'credentials'`).Scan(&stored)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if len(stored) == 16+32 {
		salt, want := stored[:16], stored[16:]
		got, err := pbkdf2.Key(sha256.New, secret, salt, credentialIterations, 32)
		if err != nil {
			return 0, err
		}
		if subtle.ConstantTimeCompare(got, want) == 1 {
			return 0, nil
		}
	}

	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return 0, err
	}
	key, err := pbkdf2.Key(sha256.New, secret, salt, credentialIterations, 32)
	if err != nil {
		return 0, err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM sessions`)
	if err != nil {
		return 0, err
	}
	removed, _ := res.RowsAffected()
	if _, err := tx.Exec(`INSERT OR REPLACE INTO meta (key, value) VALUES ('credentials', ?)`, append(salt, key...)); err != nil {
		return 0, err
	}
	return removed, tx.Commit()
}

func (s *sessionStore) close() error {
	return s.db.Close()
}
