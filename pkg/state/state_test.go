package state

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestNewStoreDefaults(t *testing.T) {
	s := NewStore("example", "1.0.0", "desc", "fast")
	snap := s.Snapshot()
	if snap.SchemaVersion != "1" {
		t.Errorf("schemaVersion = %q", snap.SchemaVersion)
	}
	if snap.Scenario.Name != "example" || snap.Scenario.Version != "1.0.0" || snap.Profile != "fast" {
		t.Errorf("scenario/profile = %+v / %q", snap.Scenario, snap.Profile)
	}
	if snap.Status.State != RunRunning || snap.Summary.Verdict != "PENDING" {
		t.Errorf("status = %+v summary = %+v", snap.Status, snap.Summary)
	}
}

func TestOverallProgress(t *testing.T) {
	s := NewStore("example", "1.0.0", "", "fast")
	s.Update(func(snap *Snapshot) {
		snap.Checks = []CheckInfo{
			{ID: "a", State: CheckDone},
			{ID: "b", State: CheckRunning, Progress: 0.5},
			{ID: "c", State: CheckPending},
		}
	})
	if got := s.Snapshot().Summary.OverallProgress; got < 0.499 || got > 0.501 {
		t.Errorf("overall progress = %v, want 0.5", got)
	}
}

func TestSetRunIDAndDeepCopy(t *testing.T) {
	s := NewStore("example", "1.0.0", "", "fast")
	s.SetRunID("20260101-000000-abcd")
	s.Update(func(snap *Snapshot) {
		snap.Nodes = []NodeInfo{{Name: "n1", Labels: map[string]string{"arch": "x86_64"}}}
	})
	cp := s.Snapshot()
	if cp.RunID != "20260101-000000-abcd" {
		t.Errorf("runID = %q", cp.RunID)
	}
	// Mutating the snapshot copy must not affect the store.
	cp.Nodes[0].Name = "hacked"
	cp.Nodes[0].Labels["arch"] = "changed"
	fresh := s.Snapshot()
	if fresh.Nodes[0].Name != "n1" || fresh.Nodes[0].Labels["arch"] != "x86_64" {
		t.Errorf("snapshot was not a deep copy: %+v", fresh.Nodes)
	}
}

func TestLogs(t *testing.T) {
	s := NewStore("example", "1.0.0", "", "fast")
	s.AddLog("info", "hello")
	s.Logf("ok", "value=%d", 7)
	snap := s.Snapshot()
	if len(snap.Logs) != 2 {
		t.Fatalf("want 2 logs, got %d", len(snap.Logs))
	}
	if snap.Logs[1].Level != "ok" || snap.Logs[1].Message != "value=7" {
		t.Errorf("log entry = %+v", snap.Logs[1])
	}
	if len(snap.Logs[0].Time) != 8 {
		t.Errorf("log time %q should be HH:MM:SS", snap.Logs[0].Time)
	}
	// Trim old entries beyond maxLogs.
	for i := 0; i < 400; i++ {
		s.AddLog("info", fmt.Sprintf("line %d", i))
	}
	snap = s.Snapshot()
	if len(snap.Logs) != 300 {
		t.Errorf("logs length = %d, want 300", len(snap.Logs))
	}
	if snap.Logs[len(snap.Logs)-1].Message != "line 399" {
		t.Errorf("last log = %q", snap.Logs[len(snap.Logs)-1].Message)
	}
}

func TestSubscribe(t *testing.T) {
	s := NewStore("example", "1.0.0", "", "fast")
	ch, cancel := s.Subscribe()
	s.Update(func(snap *Snapshot) { snap.Status.Message = "x" })
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("subscriber was not notified")
	}
	cancel()
	s.Update(func(snap *Snapshot) { snap.Status.Message = "y" })
	select {
	case <-ch:
		t.Fatal("subscriber notified after cancel")
	case <-time.After(20 * time.Millisecond):
	}
}

func TestJSONShape(t *testing.T) {
	s := NewStore("example", "1.0.0", "d", "fast")
	data, err := json.Marshal(s.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"schemaVersion":"1"`, `"scenario"`, `"summary"`, `"status"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("snapshot JSON missing %s: %s", want, data)
		}
	}
}
