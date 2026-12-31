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

const baseSchema = `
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

const adminMigration = `
ALTER TABLE users ADD COLUMN is_admin INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN enabled INTEGER NOT NULL DEFAULT 1;
UPDATE users SET is_admin = 1 WHERE id = (SELECT MIN(id) FROM users);
CREATE TABLE settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    registration_open INTEGER NOT NULL
);
INSERT INTO settings(id, registration_open) VALUES (1, 1);
PRAGMA user_version = 1;
`

const draftMigration = `
ALTER TABLE notes ADD COLUMN draft_key TEXT;
CREATE UNIQUE INDEX notes_owner_draft ON notes(user_id, draft_key);
PRAGMA user_version = 2;
`

const categoryMigration = `
CREATE TABLE categories (
    id INTEGER PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    name_key TEXT NOT NULL,
    UNIQUE(user_id, name_key),
    UNIQUE(user_id, id)
);
INSERT INTO categories(user_id, name, name_key)
SELECT id, 'Default', 'default' FROM users;
CREATE TRIGGER users_default_category AFTER INSERT ON users BEGIN
    INSERT INTO categories(user_id, name, name_key) VALUES (NEW.id, 'Default', 'default');
END;

CREATE TABLE categorized_notes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title TEXT NOT NULL,
    body TEXT NOT NULL,
    updated_at INTEGER NOT NULL,
    draft_key TEXT,
    category_id INTEGER NOT NULL,
    FOREIGN KEY (user_id, category_id) REFERENCES categories(user_id, id)
);
INSERT INTO categorized_notes(id, user_id, title, body, updated_at, draft_key, category_id)
SELECT notes.id, notes.user_id, notes.title, notes.body, notes.updated_at, notes.draft_key, categories.id
FROM notes JOIN categories ON categories.user_id = notes.user_id AND categories.name_key = 'default';

-- Copy the sequence as well as the rows so deleted note IDs are never reused.
DELETE FROM sqlite_sequence WHERE name = 'categorized_notes';
INSERT INTO sqlite_sequence(name, seq) SELECT 'categorized_notes', seq FROM sqlite_sequence WHERE name = 'notes';
DROP TABLE notes;
ALTER TABLE categorized_notes RENAME TO notes;
CREATE INDEX notes_owner_updated ON notes(user_id, updated_at DESC, id DESC);
CREATE INDEX notes_owner_category_updated ON notes(user_id, category_id, updated_at DESC, id DESC);
CREATE UNIQUE INDEX notes_owner_draft ON notes(user_id, draft_key);
PRAGMA user_version = 3;
`

const shareMigration = `
ALTER TABLE notes ADD COLUMN share_token TEXT;
CREATE UNIQUE INDEX notes_share_token ON notes(share_token) WHERE share_token IS NOT NULL;
PRAGMA user_version = 4;
`

type user struct {
	ID       int64
	Username string
	IsAdmin  bool
	Enabled  bool
}

type note struct {
	ID         int64
	Title      string
	Body       string
	UpdatedAt  int64
	CategoryID int64
	Shared     bool
	ShareToken string
}

type category struct {
	ID   int64
	Name string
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
	if err := initializeSchema(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize SQLite: %w", err)
	}
	return &store{db}, nil
}

func initializeSchema(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == 0 {
		if _, err := tx.Exec(baseSchema + adminMigration); err != nil {
			return err
		}
	}
	if version < 2 {
		if _, err := tx.Exec(draftMigration); err != nil {
			return err
		}
	}
	if version < 3 {
		if _, err := tx.Exec(categoryMigration); err != nil {
			return err
		}
	}
	if version < 4 {
		if _, err := tx.Exec(shareMigration); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *store) registrationOpen(ctx context.Context) (bool, error) {
	var open bool
	err := s.QueryRowContext(ctx, "SELECT registration_open FROM settings WHERE id = 1").Scan(&open)
	return open, err
}

func (s *store) setRegistrationOpen(ctx context.Context, open bool) error {
	return requireChangedRow(s.ExecContext(ctx, "UPDATE settings SET registration_open = ? WHERE id = 1", open))
}

func (s *store) createUser(ctx context.Context, username string, salt, key []byte) (int64, error) {
	// 在同一条写入语句中检查注册开关和首个账号，避免并发注册时重复授予权限。
	var id int64
	err := s.QueryRowContext(ctx, `
		INSERT INTO users(username, username_key, password_salt, password_key, is_admin)
		SELECT ?, ?, ?, ?, NOT EXISTS (SELECT 1 FROM users)
		FROM settings WHERE id = 1 AND registration_open = 1
		RETURNING id
	`, username, strings.ToLower(username), salt, key).Scan(&id)
	return id, err
}

func (s *store) users(ctx context.Context) ([]user, error) {
	rows, err := s.QueryContext(ctx, "SELECT id, username, is_admin, enabled FROM users ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var users []user
	for rows.Next() {
		var u user
		if err := rows.Scan(&u.ID, &u.Username, &u.IsAdmin, &u.Enabled); err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

func (s *store) setUserEnabled(ctx context.Context, id int64, enabled bool) error {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := requireChangedRow(tx.ExecContext(ctx, "UPDATE users SET enabled = ? WHERE id = ? AND is_admin = 0", enabled, id)); err != nil {
		return err
	}
	if !enabled {
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", id); err != nil {
			return err
		}
	}
	return tx.Commit()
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
	if err := requireChangedRow(tx.ExecContext(ctx, `
		INSERT INTO sessions(token_hash, user_id, expires_at)
		SELECT ?, id, ? FROM users WHERE id = ? AND enabled = 1
	`, tokenHash, expiry.Unix(), userID)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *store) sessionUser(ctx context.Context, tokenHash []byte) (user, error) {
	var signedIn user
	err := s.QueryRowContext(ctx, `
		SELECT users.id, users.username, users.is_admin, users.enabled
		FROM sessions JOIN users ON users.id = sessions.user_id
		WHERE sessions.token_hash = ? AND sessions.expires_at > ? AND users.enabled = 1
	`, tokenHash, time.Now().Unix()).Scan(&signedIn.ID, &signedIn.Username, &signedIn.IsAdmin, &signedIn.Enabled)
	return signedIn, err
}

func (s *store) deleteSession(ctx context.Context, tokenHash []byte) error {
	_, err := s.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", tokenHash)
	return err
}

func (s *store) categories(ctx context.Context, userID int64) ([]category, error) {
	rows, err := s.QueryContext(ctx, `
		SELECT id, name FROM categories WHERE user_id = ?
		ORDER BY (name_key = 'default') DESC, name_key
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var categories []category
	for rows.Next() {
		var entry category
		if err := rows.Scan(&entry.ID, &entry.Name); err != nil {
			return nil, err
		}
		categories = append(categories, entry)
	}
	return categories, rows.Err()
}

func (s *store) createCategory(ctx context.Context, userID int64, name string) (int64, error) {
	var id int64
	err := s.QueryRowContext(ctx, `
		INSERT INTO categories (user_id, name, name_key) VALUES (?, ?, ?)
		ON CONFLICT(user_id, name_key) DO NOTHING
		RETURNING id
	`, userID, name, strings.ToLower(name)).Scan(&id)
	return id, err
}

func (s *store) ownsCategory(ctx context.Context, userID, categoryID int64) (bool, error) {
	var exists bool
	err := s.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM categories WHERE user_id = ? AND id = ?)",
		userID, categoryID).Scan(&exists)
	return exists, err
}

func (s *store) notes(ctx context.Context, userID, categoryID int64) ([]note, error) {
	query := `
		SELECT id, title, substr(body, 1, 160), updated_at, share_token IS NOT NULL
		FROM notes WHERE user_id = ?
	`
	args := []any{userID}
	if categoryID != 0 {
		query += " AND category_id = ?"
		args = append(args, categoryID)
	}
	rows, err := s.QueryContext(ctx, query+" ORDER BY updated_at DESC, id DESC", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var notes []note
	for rows.Next() {
		var entry note
		if err := rows.Scan(&entry.ID, &entry.Title, &entry.Body, &entry.UpdatedAt, &entry.Shared); err != nil {
			return nil, err
		}
		entry.Body = strings.Join(strings.Fields(entry.Body), " ")
		notes = append(notes, entry)
	}
	return notes, rows.Err()
}

func (s *store) note(ctx context.Context, userID, noteID int64) (note, error) {
	var entry note
	err := s.QueryRowContext(ctx, `
		SELECT id, title, body, updated_at, category_id, COALESCE(share_token, '')
		FROM notes WHERE user_id = ? AND id = ?
	`, userID, noteID).Scan(&entry.ID, &entry.Title, &entry.Body, &entry.UpdatedAt, &entry.CategoryID, &entry.ShareToken)
	return entry, err
}

func noteExcerpt(body string) string {
	count := 0
	for i := range body {
		if count == 160 {
			body = body[:i]
			break
		}
		count++
	}
	return strings.Join(strings.Fields(body), " ")
}

func (s *store) createNote(ctx context.Context, userID int64, entry note, draftKey string) (int64, int64, error) {
	var id, categoryID int64
	// A first save may have succeeded even if its response never reached the editor.
	err := s.QueryRowContext(ctx, `
		INSERT INTO notes(user_id, title, body, updated_at, draft_key, category_id)
		VALUES (?, ?, ?, ?, NULLIF(?, ''),
			COALESCE(NULLIF(?, 0), (SELECT id FROM categories WHERE user_id = ? AND name_key = 'default')))
		ON CONFLICT(user_id, draft_key) DO UPDATE SET
			title = excluded.title, body = excluded.body, updated_at = excluded.updated_at,
			category_id = COALESCE(NULLIF(?, 0), notes.category_id)
		RETURNING id, category_id
	`, userID, entry.Title, entry.Body, entry.UpdatedAt, draftKey,
		entry.CategoryID, userID, entry.CategoryID).Scan(&id, &categoryID)
	return id, categoryID, err
}

func (s *store) updateNote(ctx context.Context, userID int64, entry note) (int64, error) {
	var categoryID int64
	err := s.QueryRowContext(ctx, `
		UPDATE notes SET title = ?, body = ?, updated_at = ?, category_id = COALESCE(NULLIF(?, 0), category_id)
		WHERE user_id = ? AND id = ?
		RETURNING category_id
	`, entry.Title, entry.Body, entry.UpdatedAt, entry.CategoryID, userID, entry.ID).Scan(&categoryID)
	return categoryID, err
}

func (s *store) deleteNote(ctx context.Context, userID, noteID int64) error {
	result, err := s.ExecContext(ctx, "DELETE FROM notes WHERE user_id = ? AND id = ?", userID, noteID)
	return requireChangedRow(result, err)
}

func (s *store) shareNote(ctx context.Context, userID, noteID int64, token string) error {
	return requireChangedRow(s.ExecContext(ctx, `
		UPDATE notes SET share_token = COALESCE(share_token, ?) WHERE user_id = ? AND id = ?
	`, token, userID, noteID))
}

func (s *store) unshareNote(ctx context.Context, userID, noteID int64, token string) (bool, error) {
	var stillShared bool
	err := s.QueryRowContext(ctx, `
		UPDATE notes SET share_token = CASE WHEN share_token = ? THEN NULL ELSE share_token END
		WHERE user_id = ? AND id = ?
		RETURNING share_token IS NOT NULL
	`, token, userID, noteID).Scan(&stillShared)
	return stillShared, err
}

func (s *store) sharedNotes(ctx context.Context, userID int64) ([]note, error) {
	rows, err := s.QueryContext(ctx, `
		SELECT id, title, updated_at, share_token FROM notes
		WHERE user_id = ? AND share_token IS NOT NULL ORDER BY updated_at DESC, id DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var notes []note
	for rows.Next() {
		var entry note
		if err := rows.Scan(&entry.ID, &entry.Title, &entry.UpdatedAt, &entry.ShareToken); err != nil {
			return nil, err
		}
		notes = append(notes, entry)
	}
	return notes, rows.Err()
}

func (s *store) sharedNote(ctx context.Context, token string) (note, error) {
	var entry note
	err := s.QueryRowContext(ctx, `
		SELECT notes.title, notes.body FROM notes JOIN users ON users.id = notes.user_id
		WHERE notes.share_token = ? AND users.enabled = 1
	`, token).Scan(&entry.Title, &entry.Body)
	return entry, err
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
