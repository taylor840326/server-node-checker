// Package artifacts keeps a local ledger of every file snc creates (reports,
// log files, pulled scenarios, remote temp directories and installed tools)
// so that `snc clean` can remove exactly what the tool generated and nothing
// else.
package artifacts

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// SchemaVersion is the on-disk ledger schema version.
const SchemaVersion = "1"

// Kind classifies a ledged artifact.
type Kind string

const (
	KindReport    Kind = "report"
	KindLog       Kind = "log"
	KindScenario  Kind = "scenario"
	KindRemoteDir Kind = "remote-dir"
	KindTool      Kind = "tool"
	KindPlugin    Kind = "plugin"
)

// Entry describes one artifact. For local files SHA256 and Size are the
// content fingerprint recorded right after snc wrote the file; if the file
// changes afterwards the entry no longer matches and clean leaves it alone
// unless --force is given.
type Entry struct {
	Type          Kind      `json:"type"`
	Path          string    `json:"path"`
	Root          string    `json:"root,omitempty"`
	Node          string    `json:"node,omitempty"`
	Address       string    `json:"address,omitempty"`
	User          string    `json:"user,omitempty"`
	Port          int       `json:"port,omitempty"`
	Local         bool      `json:"local,omitempty"`
	RunID         string    `json:"runId,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
	SHA256        string    `json:"sha256,omitempty"`
	Size          int64     `json:"size,omitempty"`
	ExistedBefore bool      `json:"existedBefore,omitempty"`
}

// Ledger is the on-disk artifact ledger.
type Ledger struct {
	SchemaVersion string  `json:"schemaVersion"`
	Entries       []Entry `json:"entries"`
}

// DefaultPath returns the ledger location:
// $XDG_STATE_HOME/snc/artifacts.json, falling back to
// ~/.local/state/snc/artifacts.json.
func DefaultPath() string {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "snc", "artifacts.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "snc", "artifacts.json")
}

// HashFile returns the hex sha256 and size of a file.
func HashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func absPath(p string) string {
	if p == "" {
		return ""
	}
	if !filepath.IsAbs(p) {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
	}
	return filepath.Clean(p)
}

// Normalize fills defaults on an entry: absolute path/root and CreatedAt.
func Normalize(e Entry) Entry {
	e.Path = absPath(e.Path)
	e.Root = absPath(e.Root)
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now().UTC()
	}
	return e
}

func sameKey(a, b Entry) bool {
	return a.Type == b.Type && a.Path == b.Path && a.Node == b.Node
}

func upsert(l *Ledger, e Entry) {
	for i := range l.Entries {
		if sameKey(l.Entries[i], e) {
			// Keep the original creation time; refresh everything else.
			e.CreatedAt = l.Entries[i].CreatedAt
			l.Entries[i] = e
			return
		}
	}
	l.Entries = append(l.Entries, e)
}

func withLock(path string, fn func() error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	df, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer df.Close()
	if err := syscall.Flock(int(df.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("lock artifacts ledger dir %s: %w", dir, err)
	}
	defer func() { _ = syscall.Flock(int(df.Fd()), syscall.LOCK_UN) }()
	return fn()
}

// Load reads the ledger. A missing ledger is an empty ledger, not an error.
func Load(path string) (*Ledger, error) {
	if path == "" {
		path = DefaultPath()
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &Ledger{SchemaVersion: SchemaVersion}, nil
	}
	if err != nil {
		return nil, err
	}
	var l Ledger
	if err := json.Unmarshal(data, &l); err != nil {
		return nil, fmt.Errorf("corrupt artifacts ledger %s: %w", path, err)
	}
	if l.SchemaVersion == "" {
		l.SchemaVersion = SchemaVersion
	}
	if l.Entries == nil {
		l.Entries = []Entry{}
	}
	return &l, nil
}

func save(path string, l *Ledger) error {
	l.SchemaVersion = SchemaVersion
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".artifacts-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// Record adds or updates one entry in the ledger. For local file kinds
// (report, log, scenario) a missing SHA256 is computed from the file.
func Record(path string, e Entry) error {
	if path == "" {
		path = DefaultPath()
	}
	if e.Type == "" {
		return errors.New("artifact type is empty")
	}
	e = Normalize(e)
	if e.Path == "" {
		return errors.New("artifact path is empty")
	}
	if e.SHA256 == "" && (e.Type == KindReport || e.Type == KindLog || e.Type == KindScenario) {
		if sha, size, err := HashFile(e.Path); err == nil {
			e.SHA256, e.Size = sha, size
		}
	}
	return withLock(path, func() error {
		l, err := Load(path)
		if err != nil {
			return err
		}
		upsert(l, e)
		return save(path, l)
	})
}

// Update loads the ledger under lock, lets fn mutate it and saves the result.
// When fn empties the ledger the ledger file (and the snc state directory if
// empty) is removed.
func Update(path string, fn func(*Ledger) error) error {
	if path == "" {
		path = DefaultPath()
	}
	return withLock(path, func() error {
		l, err := Load(path)
		if err != nil {
			return err
		}
		if err := fn(l); err != nil {
			return err
		}
		if len(l.Entries) == 0 {
			return removeLedger(path)
		}
		return save(path, l)
	})
}

// Remove drops every entry matched by match. When the ledger becomes empty
// the ledger file and the now-empty snc state directory are removed.
func Remove(path string, match func(Entry) bool) error {
	if path == "" {
		path = DefaultPath()
	}
	return withLock(path, func() error {
		l, err := Load(path)
		if err != nil {
			return err
		}
		kept := make([]Entry, 0, len(l.Entries))
		changed := false
		for _, e := range l.Entries {
			if match(e) {
				changed = true
				continue
			}
			kept = append(kept, e)
		}
		if !changed {
			return nil
		}
		l.Entries = kept
		if len(l.Entries) == 0 {
			return removeLedger(path)
		}
		return save(path, l)
	})
}

func removeLedger(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	dir := filepath.Dir(path)
	if filepath.Base(dir) == "snc" {
		// Only prune the tool-owned state directory, and only when empty.
		_ = os.Remove(dir)
	}
	return nil
}
