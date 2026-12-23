// Package history keeps a record of every change Croft made to the stack.
package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"

	_ "modernc.org/sqlite" // It needs no C compiler, so Croft stays one static file.
)

// Result says how a change ended.
type Result string

// The ways a change can end.
const (
	// Running means it hasn't ended. If nothing is running, Croft was cut off.
	Running  Result = "running"
	Worked   Result = "worked"
	NotFixed Result = "not fixed"
	Failed   Result = "failed"
	// Undone means that Croft put everything back.
	Undone Result = "undone"
	// Unfinished means that a new stack runs, and that the steps which wait for one
	// of its apps are still to be done. That is also so if Croft was cut off then.
	Unfinished Result = "unfinished"
)

// An Entry is one change.
type Entry struct {
	ID       int64           `json:"id"`
	Title    string          `json:"title"`
	Plan     json.RawMessage `json:"plan"`
	Started  time.Time       `json:"started"`
	Finished time.Time       `json:"finished,omitzero"`
	Result   Result          `json:"result"`
	// Step is how many steps were done.
	Step int `json:"step"`
	// Say is what Croft told the user at the end.
	Say string `json:"say"`
}

// ErrBusy means another copy of Croft is changing something.
var ErrBusy = errors.New("another Croft is changing something right now. Wait until it's done")

// A Log is the record. One copy of Croft can have it open for writing at a time.
type Log struct {
	db   *sql.DB
	lock *os.File
}

// Open opens the record in a folder to write in it, and makes it if needed.
func Open(ctx context.Context, dir string) (*Log, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // Croft chose this folder.
	if err != nil {
		return nil, err
	}
	// Linux drops the lock when the process ends, however it ends.
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil { //nolint:gosec // A file number fits.
		_ = lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "history.db")+"?_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=busy_timeout(2000)")
	if err == nil {
		_, err = db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS changes (
			id INTEGER PRIMARY KEY, title TEXT NOT NULL, plan TEXT NOT NULL,
			started INTEGER NOT NULL, finished INTEGER NOT NULL DEFAULT 0,
			result TEXT NOT NULL, step INTEGER NOT NULL DEFAULT 0, say TEXT NOT NULL DEFAULT '')`)
	}
	l := &Log{db: db, lock: lock}
	if err != nil {
		return nil, errors.Join(err, l.Close())
	}
	return l, nil
}

// Close lets another copy of Croft make changes.
func (l *Log) Close() error {
	var err error
	if l.db != nil {
		err = l.db.Close()
	}
	return errors.Join(err, l.lock.Close())
}

// Rest lets other copies of Croft make changes while this one only waits.
func (l *Log) Rest() error {
	return syscall.Flock(int(l.lock.Fd()), syscall.LOCK_UN) //nolint:gosec // A file number fits.
}

// Resume ends Rest. It returns ErrBusy if another Croft changes something now.
func (l *Log) Resume() error {
	err := syscall.Flock(int(l.lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) //nolint:gosec // A file number fits.
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrBusy
	}
	return err
}

// Newest returns the ID of the last change.
func (l *Log) Newest(ctx context.Context) (id int64, err error) {
	err = l.db.QueryRowContext(ctx, "SELECT COALESCE(MAX(id), 0) FROM changes").Scan(&id)
	return id, err
}

// Begin records a change before its first step.
func (l *Log) Begin(ctx context.Context, title string, plan any) (int64, error) {
	data, err := json.Marshal(plan)
	if err != nil {
		return 0, err
	}
	done, err := l.db.ExecContext(ctx, "INSERT INTO changes (title, plan, started, result) VALUES (?, ?, ?, ?)", title, string(data), time.Now().Unix(), Running)
	if err != nil {
		return 0, err
	}
	return done.LastInsertId()
}

// Did records that the first n steps are done.
func (l *Log) Did(ctx context.Context, id int64, n int) error {
	_, err := l.db.ExecContext(ctx, "UPDATE changes SET step = ? WHERE id = ?", n, id)
	return err
}

// End records how a change went.
func (l *Log) End(ctx context.Context, id int64, result Result, say string) error {
	_, err := l.db.ExecContext(ctx, "UPDATE changes SET finished = ?, result = ?, say = ? WHERE id = ?", time.Now().Unix(), result, say, id)
	return err
}

// Read returns every change, with the newest first, also while a Croft makes one.
// changing says whether one does. If not, a change that is still Running was cut off.
func Read(ctx context.Context, dir string) (entries []Entry, changing bool, err error) {
	file := filepath.Join(dir, "history.db")
	if _, err := os.Stat(file); errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	db, err := sql.Open("sqlite", "file:"+file+"?mode=ro&_pragma=busy_timeout(2000)")
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = db.Close() }()
	if entries, err = list(ctx, db); err != nil || len(entries) == 0 || entries[0].Result != Running {
		return entries, false, err
	}
	// Croft tries the lock only now, because it could get in the way of a change that begins.
	lock, err := os.Open(filepath.Join(dir, "lock")) //nolint:gosec // Croft chose this folder.
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = lock.Close() }()
	err = syscall.Flock(int(lock.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) //nolint:gosec // A file number fits.
	if err == nil {
		// It may have ended since Croft read the list.
		entries, err = list(ctx, db)
		return entries, false, err
	}
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return entries, true, nil
	}
	return nil, false, err
}

// Entries returns every change, with the newest first.
func (l *Log) Entries(ctx context.Context) ([]Entry, error) { return list(ctx, l.db) }

func list(ctx context.Context, db *sql.DB) ([]Entry, error) {
	rows, err := db.QueryContext(ctx, "SELECT id, title, plan, started, finished, result, step, say FROM changes ORDER BY id DESC")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var entries []Entry
	for rows.Next() {
		var e Entry
		var plan string
		var started, finished int64
		if err := rows.Scan(&e.ID, &e.Title, &plan, &started, &finished, &e.Result, &e.Step, &e.Say); err != nil {
			return nil, err
		}
		e.Plan, e.Started = json.RawMessage(plan), time.Unix(started, 0)
		if finished > 0 {
			e.Finished = time.Unix(finished, 0)
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}
