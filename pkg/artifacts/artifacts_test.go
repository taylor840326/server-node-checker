package artifacts

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestDefaultPath(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_STATE_HOME", tmp)
	want := filepath.Join(tmp, "snc", "artifacts.json")
	if got := DefaultPath(); got != want {
		t.Fatalf("DefaultPath() = %q, want %q", got, want)
	}

	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", home)
	want = filepath.Join(home, ".local", "state", "snc", "artifacts.json")
	if got := DefaultPath(); got != want {
		t.Fatalf("DefaultPath() with HOME = %q, want %q", got, want)
	}
}

func TestHashFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("hello"))
	want := hex.EncodeToString(sum[:])
	got, size, err := HashFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if got != want || size != 5 {
		t.Fatalf("HashFile() = %q, %d; want %q, 5", got, size, want)
	}
	if _, _, err := HashFile(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("HashFile(missing) expected error")
	}
}

func TestRecordLoadRemove(t *testing.T) {
	tmp := t.TempDir()
	ledger := filepath.Join(tmp, "snc", "artifacts.json")
	report := filepath.Join(tmp, "snc-report.json")
	if err := os.WriteFile(report, []byte(`{"a":1}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Missing ledger loads as empty.
	l, err := Load(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Entries) != 0 {
		t.Fatalf("entries = %d, want 0", len(l.Entries))
	}

	if err := Record(ledger, Entry{Type: KindReport, Path: report, RunID: "r1"}); err != nil {
		t.Fatal(err)
	}
	l, err = Load(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(l.Entries))
	}
	e := l.Entries[0]
	if e.SHA256 == "" || e.Size != 7 {
		t.Fatalf("entry = %+v, want sha and size 7", e)
	}
	if e.CreatedAt.IsZero() {
		t.Fatal("CreatedAt not set")
	}

	// Upsert same key refreshes content and preserves CreateAt.
	first := e.CreatedAt
	if err := os.WriteFile(report, []byte(`{"a":22}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Record(ledger, Entry{Type: KindReport, Path: report, RunID: "r2"}); err != nil {
		t.Fatal(err)
	}
	l, _ = Load(ledger)
	if len(l.Entries) != 1 {
		t.Fatalf("entries after upsert = %d, want 1", len(l.Entries))
	}
	if l.Entries[0].Size != 8 || l.Entries[0].RunID != "r2" || !l.Entries[0].CreatedAt.Equal(first) {
		t.Fatalf("upsert entry = %+v", l.Entries[0])
	}

	logf := filepath.Join(tmp, "run.log")
	if err := os.WriteFile(logf, []byte("line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Record(ledger, Entry{Type: KindLog, Path: logf}); err != nil {
		t.Fatal(err)
	}

	// Remove one entry; ledger stays with the other.
	if err := Remove(ledger, func(e Entry) bool { return e.Type == KindReport }); err != nil {
		t.Fatal(err)
	}
	l, _ = Load(ledger)
	if len(l.Entries) != 1 || l.Entries[0].Type != KindLog {
		t.Fatalf("entries after remove = %+v", l.Entries)
	}
	if _, err := os.Stat(ledger); err != nil {
		t.Fatalf("ledger should still exist: %v", err)
	}

	// Removing the last entry deletes ledger and the empty snc state dir.
	if err := Remove(ledger, func(e Entry) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ledger); !os.IsNotExist(err) {
		t.Fatalf("ledger should be gone, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Dir(ledger)); !os.IsNotExist(err) {
		t.Fatalf("empty state dir should be gone, stat err = %v", err)
	}
}

func TestRecordUpsertKeyIncludesNode(t *testing.T) {
	tmp := t.TempDir()
	ledger := filepath.Join(tmp, "snc", "artifacts.json")
	if err := Record(ledger, Entry{Type: KindTool, Path: "/usr/local/bin/stress-ng", Root: "/usr/local/bin", Node: "n1", Address: "10.0.0.1", SHA256: "aa"}); err != nil {
		t.Fatal(err)
	}
	if err := Record(ledger, Entry{Type: KindTool, Path: "/usr/local/bin/stress-ng", Root: "/usr/local/bin", Node: "n2", Address: "10.0.0.2", SHA256: "bb"}); err != nil {
		t.Fatal(err)
	}
	l, err := Load(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Entries) != 2 {
		t.Fatalf("entries = %d, want 2 (different nodes)", len(l.Entries))
	}
}

func TestNormalize(t *testing.T) {
	e := Normalize(Entry{Type: KindReport, Path: "rel/file.json", Root: "rel"})
	if !filepath.IsAbs(e.Path) || !filepath.IsAbs(e.Root) {
		t.Fatalf("Normalize did not absolutize: %+v", e)
	}
	if e.CreatedAt.IsZero() {
		t.Fatal("Normalize did not set CreatedAt")
	}
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	e2 := Normalize(Entry{Type: KindReport, Path: "/x", CreatedAt: when})
	if !e2.CreatedAt.Equal(when) {
		t.Fatalf("Normalize overwrote CreatedAt: %v", e2.CreatedAt)
	}
}

func TestRecordRejectsBadEntry(t *testing.T) {
	ledger := filepath.Join(t.TempDir(), "snc", "artifacts.json")
	if err := Record(ledger, Entry{Type: "", Path: "/x"}); err == nil {
		t.Fatal("expected error for empty type")
	}
	if err := Record(ledger, Entry{Type: KindReport, Path: ""}); err == nil {
		t.Fatal("expected error for empty path")
	}
}

func TestCorruptLedger(t *testing.T) {
	tmp := t.TempDir()
	ledger := filepath.Join(tmp, "snc", "artifacts.json")
	if err := os.MkdirAll(filepath.Dir(ledger), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ledger, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(ledger); err == nil {
		t.Fatal("Load(corrupt) expected error")
	}
	if err := Record(ledger, Entry{Type: KindReport, Path: "/tmp/x"}); err == nil {
		t.Fatal("Record(corrupt) expected error")
	}
	data, _ := os.ReadFile(ledger)
	if string(data) != "{not json" {
		t.Fatalf("corrupt ledger was overwritten: %q", data)
	}
}

func TestUpdate(t *testing.T) {
	tmp := t.TempDir()
	ledger := filepath.Join(tmp, "snc", "artifacts.json")
	if err := Record(ledger, Entry{Type: KindReport, Path: "/tmp/a", SHA256: "aa"}); err != nil {
		t.Fatal(err)
	}
	err := Update(ledger, func(l *Ledger) error {
		l.Entries[0].RunID = "changed"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	l, _ := Load(ledger)
	if len(l.Entries) != 1 || l.Entries[0].RunID != "changed" {
		t.Fatalf("entries = %+v", l.Entries)
	}
	// Emptied ledger removes the file and directory.
	if err := Update(ledger, func(l *Ledger) error { l.Entries = nil; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ledger); !os.IsNotExist(err) {
		t.Fatalf("ledger should be gone: %v", err)
	}
}

func TestConcurrentRecord(t *testing.T) {
	tmp := t.TempDir()
	ledger := filepath.Join(tmp, "snc", "artifacts.json")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			p := filepath.Join(tmp, fmt.Sprintf("r%d.json", i))
			_ = os.WriteFile(p, []byte(fmt.Sprintf("{} %d", i)), 0o644)
			if err := Record(ledger, Entry{Type: KindReport, Path: p}); err != nil {
				t.Errorf("Record: %v", err)
			}
		}(i)
	}
	wg.Wait()
	l, err := Load(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Entries) != 8 {
		t.Fatalf("entries = %d, want 8", len(l.Entries))
	}
}
