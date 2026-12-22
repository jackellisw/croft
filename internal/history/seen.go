package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// seenFile is apart from the record of changes, because looking must never get
// in the way of a change.
const seenFile = "seen.db"

// See remembers something that Croft saw. It replaces what Croft saw earlier
// about the same thing, and keeps only the last most things of a kind.
func See(ctx context.Context, dir, kind, about string, what any, most int) error {
	data, err := json.Marshal(what)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, seenFile)+"?_pragma=busy_timeout(5000)&_txlock=immediate")
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // It does nothing after a commit.
	for _, step := range []struct {
		say  string
		with []any
	}{
		{"CREATE TABLE IF NOT EXISTS seen (id INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT NOT NULL, about TEXT NOT NULL, what TEXT NOT NULL)", nil},
		{"DELETE FROM seen WHERE kind = ? AND about = ?", []any{kind, about}},
		{"INSERT INTO seen (kind, about, what) VALUES (?, ?, ?)", []any{kind, about, string(data)}},
		{"DELETE FROM seen WHERE kind = ? AND id NOT IN (SELECT id FROM seen WHERE kind = ? ORDER BY id DESC LIMIT ?)", []any{kind, kind, most}},
	} {
		if _, err := tx.ExecContext(ctx, step.say, step.with...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Seen returns what Croft remembers of a kind, with the newest first.
func Seen[T any](ctx context.Context, dir, kind string) ([]T, error) {
	file := filepath.Join(dir, seenFile)
	if _, err := os.Stat(file); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	db, err := sql.Open("sqlite", "file:"+file+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, "SELECT what FROM seen WHERE kind = ? ORDER BY id DESC", kind)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var found []T
	for rows.Next() {
		var text string
		var what T
		if err := rows.Scan(&text); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(text), &what); err != nil {
			return nil, err
		}
		found = append(found, what)
	}
	return found, rows.Err()
}
