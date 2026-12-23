// Package approval lets a person, and nobody else, agree to a change.
//
// An agent can run Croft's own commands, so a command alone proves nothing.
// The Croft password is something that an agent doesn't have.
package approval

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	// Shortest is the length a new password must have.
	Shortest = 8
	// rounds follows OWASP's advice for PBKDF2 with SHA-256.
	// https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html
	rounds = 600_000
	// lasts is how long an approval is good for.
	lasts = 5 * time.Minute
)

// These are the reasons for saying no.
var (
	ErrNoPassword = errors.New("there is no Croft password yet. Set one with: croft password")
	ErrWrong      = errors.New("that isn't the Croft password")
	ErrNotForThis = errors.New("the approval was for another plan")
	ErrUsed       = errors.New("the approval has been used")
	ErrExpired    = errors.New("the approval is too old")
	ErrTooOften   = errors.New("the password was wrong too often. Wait half a minute")
)

// An Approval is one person's yes to one plan. Only Give makes a useful one.
type Approval struct {
	plan  string
	until time.Time
	mu    sync.Mutex
	used  bool
}

// Give checks the password and approves the plan with this ID.
func Give(file, password, plan string) (*Approval, error) {
	if err := Check(file, password); err != nil {
		return nil, err
	}
	return &Approval{plan: plan, until: time.Now().Add(lasts)}, nil
}

// Use spends the approval on a plan. It works once.
func (a *Approval) Use(plan string) error {
	if a == nil {
		return ErrNotForThis
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case a.plan == "" || a.plan != plan:
		return ErrNotForThis
	case a.used:
		return ErrUsed
	case time.Now().After(a.until):
		return ErrExpired
	}
	a.used = true
	return nil
}

// For passes a yes that was used for one plan on to another. The caller has to make
// sure that everything in there was in the first one.
func (a *Approval) For(whole, part string) *Approval {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.used || a.plan != whole {
		return nil
	}
	return &Approval{plan: part, until: time.Now().Add(lasts)}
}

// saved is what the password file holds. Nobody can get the password back out of it.
type saved struct {
	Salt   []byte `json:"salt"`
	Rounds int    `json:"rounds"`
	Hash   []byte `json:"hash"`
}

// Exists reports whether someone has set a password.
func Exists(file string) (bool, error) {
	_, err := read(file)
	if errors.Is(err, ErrNoPassword) {
		return false, nil
	}
	return err == nil, err
}

// Stamp changes with every new password, also if it is the same word again. It is
// empty if there is no password. It is as secret as the file.
func Stamp(file string) (string, error) {
	s, err := read(file)
	if errors.Is(err, ErrNoPassword) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(append(s.Salt, s.Hash...))
	return hex.EncodeToString(sum[:]), nil
}

// Set saves a new password. It needs the current one, if there is one.
func Set(file, current, next string) error {
	if err := Check(file, current); err != nil && !errors.Is(err, ErrNoPassword) {
		return err
	}
	if len(next) < Shortest {
		return fmt.Errorf("a password needs at least %d characters", Shortest)
	}
	s := saved{Salt: make([]byte, 16), Rounds: rounds}
	_, _ = rand.Read(s.Salt) // It never fails.
	var err error
	if s.Hash, err = hash(next, s); err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	draft, err := os.CreateTemp(filepath.Dir(file), ".password-*") // Only its owner can open it.
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(draft.Name()) }()
	_, err = draft.Write(data)
	if err := errors.Join(err, draft.Close()); err != nil {
		return err
	}
	return os.Rename(draft.Name(), file)
}

// Check reports whether this is the password. It approves nothing.
func Check(file, password string) error {
	s, err := read(file)
	if err != nil {
		return err
	}
	given, err := hash(password, s)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare(given, s.Hash) != 1 {
		return ErrWrong
	}
	return nil
}

func read(file string) (saved, error) {
	data, err := os.ReadFile(file) //nolint:gosec // Croft chose this file.
	if errors.Is(err, fs.ErrNotExist) {
		return saved{}, ErrNoPassword
	}
	if err != nil {
		return saved{}, err
	}
	var s saved
	if err := json.Unmarshal(data, &s); err != nil || len(s.Salt) == 0 || s.Rounds < 1 || len(s.Hash) != sha256.Size {
		return saved{}, fmt.Errorf("croft doesn't understand %s. Delete it, then set a new password", file)
	}
	return s, nil
}

func hash(password string, s saved) ([]byte, error) {
	return pbkdf2.Key(sha256.New, password, s.Salt, s.Rounds, sha256.Size)
}
