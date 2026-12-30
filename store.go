package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const schema = `
CREATE TABLE IF NOT EXISTS users (
    id INTEGER PRIMARY KEY,
    username TEXT NOT NULL,
    username_key TEXT NOT NULL UNIQUE,
    password_salt BLOB NOT NULL,
    password_key BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
    token_hash BLOB PRIMARY KEY NOT NULL,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS sessions_expiry ON sessions(expires_at);
CREATE TABLE IF NOT EXISTS notes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title TEXT NOT NULL,
    body TEXT NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS notes_owner_updated ON notes(user_id, updated_at DESC, id DESC);
`

type user struct {
	ID       int64
	Username string
}

type note struct {
	ID        int64
	Title     string
	Body      string
	UpdatedAt int64
}

type store struct {
	*sql.DB
}

func openStore(path string) (*store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(absolute), 0700); err != nil {
		return nil, err
	}

	sqlitePath := filepath.ToSlash(absolute)
	if !strings.HasPrefix(sqlitePath, "/") {
		sqlitePath = "/" + sqlitePath
	}
	options := url.Values{"_pragma": {"busy_timeout(5000)", "foreign_keys(1)", "journal_mode(WAL)"}}
	dsn := url.URL{Scheme: "file", Path: sqlitePath, RawQuery: options.Encode()}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}

	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize SQLite: %w", err)
	}
	return &store{db}, nil
}

func (s *store) createUser(ctx context.Context, username string, salt, key []byte) (int64, error) {
	result, err := s.ExecContext(ctx,
		"INSERT INTO users(username, username_key, password_salt, password_key) VALUES (?, ?, ?, ?)",
		username, strings.ToLower(username), salt, key)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

func (s *store) credentials(ctx context.Context, username string) (int64, []byte, []byte, error) {
	var id int64
	var salt, key []byte
	err := s.QueryRowContext(ctx,
		"SELECT id, password_salt, password_key FROM users WHERE username_key = ?",
		strings.ToLower(username)).Scan(&id, &salt, &key)
	return id, salt, key, err
}

func duplicateUsername(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE
}

func (s *store) createSession(ctx context.Context, userID int64, tokenHash []byte, expiry time.Time) error {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at <= ?", time.Now().Unix()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO sessions(token_hash, user_id, expires_at) VALUES (?, ?, ?)",
		tokenHash, userID, expiry.Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *store) sessionUser(ctx context.Context, tokenHash []byte) (user, error) {
	var signedIn user
	err := s.QueryRowContext(ctx, `
		SELECT users.id, users.username
		FROM sessions JOIN users ON users.id = sessions.user_id
		WHERE sessions.token_hash = ? AND sessions.expires_at > ?
	`, tokenHash, time.Now().Unix()).Scan(&signedIn.ID, &signedIn.Username)
	return signedIn, err
}

func (s *store) deleteSession(ctx context.Context, tokenHash []byte) error {
	_, err := s.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", tokenHash)
	return err
}

func (s *store) notes(ctx context.Context, userID int64) ([]note, error) {
	rows, err := s.QueryContext(ctx, `
		SELECT id, title, substr(body, 1, 160), updated_at
		FROM notes WHERE user_id = ? ORDER BY updated_at DESC, id DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var notes []note
	for rows.Next() {
		var entry note
		if err := rows.Scan(&entry.ID, &entry.Title, &entry.Body, &entry.UpdatedAt); err != nil {
			return nil, err
		}
		entry.Body = strings.Join(strings.Fields(entry.Body), " ")
		notes = append(notes, entry)
	}
	return notes, rows.Err()
}

func (s *store) note(ctx context.Context, userID, noteID int64) (note, error) {
	var entry note
	err := s.QueryRowContext(ctx, "SELECT id, title, body, updated_at FROM notes WHERE user_id = ? AND id = ?",
		userID, noteID).Scan(&entry.ID, &entry.Title, &entry.Body, &entry.UpdatedAt)
	return entry, err
}

func (s *store) createNote(ctx context.Context, userID int64, entry note) (int64, error) {
	result, err := s.ExecContext(ctx, "INSERT INTO notes(user_id, title, body, updated_at) VALUES (?, ?, ?, ?)",
		userID, entry.Title, entry.Body, time.Now().UnixMilli())
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

func (s *store) updateNote(ctx context.Context, userID int64, entry note) error {
	result, err := s.ExecContext(ctx, "UPDATE notes SET title = ?, body = ?, updated_at = ? WHERE user_id = ? AND id = ?",
		entry.Title, entry.Body, time.Now().UnixMilli(), userID, entry.ID)
	return requireChangedRow(result, err)
}

func (s *store) deleteNote(ctx context.Context, userID, noteID int64) error {
	result, err := s.ExecContext(ctx, "DELETE FROM notes WHERE user_id = ? AND id = ?", userID, noteID)
	return requireChangedRow(result, err)
}

func requireChangedRow(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return sql.ErrNoRows
	}
	return err
}
