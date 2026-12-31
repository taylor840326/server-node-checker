// Package state holds the live run snapshot shared by the TUI, the HTTP API
// and the report writer. The JSON shape is documented in
// docs/architecture/schemas/status.schema.json.
package state

import (
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

// Run-level states.
const (
	RunRunning     = "running"
	RunPassed      = "passed"
	RunFailed      = "failed"
	RunError       = "error"
	RunInterrupted = "interrupted"
)

// Check-level states.
const (
	CheckPending = "pending"
	CheckRunning = "running"
	CheckDone    = "done"
)

// Snapshot is the status document served by GET /api/v1/status.
type Snapshot struct {
	SchemaVersion string       `json:"schemaVersion"`
	RunID         string       `json:"runId,omitempty"`
	Status        Status       `json:"status"`
	Scenario      ScenarioInfo `json:"scenario"`
	Profile       string       `json:"profile"`
	Nodes         []NodeInfo   `json:"nodes"`
	Checks        []CheckInfo  `json:"checks"`
	Summary       Summary      `json:"summary"`
	Logs          []LogEntry   `json:"logs,omitempty"`
}

// Status is the run status block.
type Status struct {
	State          string   `json:"state"`
	Message        string   `json:"message,omitempty"`
	StartedAt      string   `json:"startedAt,omitempty"`
	UpdatedAt      string   `json:"updatedAt,omitempty"`
	ElapsedSeconds float64  `json:"elapsedSeconds"`
	EtaSeconds     *float64 `json:"etaSeconds,omitempty"`
	ExitCode       *int     `json:"exitCode,omitempty"`
}

// ScenarioInfo identifies the scenario being executed.
type ScenarioInfo struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
}

// NodeInfo is the live state of one target node.
type NodeInfo struct {
	Name         string            `json:"name"`
	Address      string            `json:"address"`
	Role         string            `json:"role"`
	State        string            `json:"state"` // unknown | online | offline
	CurrentCheck string            `json:"currentCheck,omitempty"`
	CheckState   string            `json:"checkState,omitempty"`
	Progress     float64           `json:"progress"`
	Verdict      string            `json:"verdict,omitempty"`
	Message      string            `json:"message,omitempty"`
	Platform     string            `json:"platform,omitempty"`
	Labels       map[string]string `json:"labels,omitempty"`
	Nics         map[string]string `json:"nics,omitempty"`
}

// CheckInfo is the live state of one check.
type CheckInfo struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Plugin           string            `json:"plugin"`
	Category         string            `json:"category,omitempty"`
	Method           string            `json:"method,omitempty"`
	State            string            `json:"state"` // pending | running | done
	Verdict          string            `json:"verdict,omitempty"`
	Progress         float64           `json:"progress"`
	DurationSeconds  float64           `json:"durationSeconds,omitempty"`
	ElapsedSeconds   float64           `json:"elapsedSeconds,omitempty"`
	RemainingSeconds float64           `json:"remainingSeconds,omitempty"`
	StartedAt        string            `json:"startedAt,omitempty"`
	FinishedAt       string            `json:"finishedAt,omitempty"`
	Message          string            `json:"message,omitempty"`
	Error            string            `json:"error,omitempty"`
	Evidence         string            `json:"evidence,omitempty"`
	Metrics          []MetricInfo      `json:"metrics,omitempty"`
	Findings         []FindingInfo     `json:"findings,omitempty"`
	NodeVerdicts     map[string]string `json:"nodeVerdicts,omitempty"`
	NodeMessages     map[string]string `json:"nodeMessages,omitempty"`
	ThresholdPercent float64           `json:"thresholdPercent,omitempty"`
	NICs             []string          `json:"nics,omitempty"`
	Pairs            []PairInfo        `json:"pairs,omitempty"`
}

// PairInfo is one directed pairwise traffic test in a check's plan/result.
type PairInfo struct {
	Index              int     `json:"index"`
	NIC                string  `json:"nic"`
	ClientNIC          string  `json:"clientNIC,omitempty"`
	ServerNIC          string  `json:"serverNIC,omitempty"`
	From               string  `json:"from"`
	To                 string  `json:"to"`
	Reverse            bool    `json:"reverse,omitempty"`
	Client             string  `json:"client"`
	Server             string  `json:"server"`
	State              string  `json:"state,omitempty"` // pending | running | done
	SumMbps            float64 `json:"sumMbps,omitempty"`
	BaselineMbps       float64 `json:"baselineMbps,omitempty"`
	UtilizationPercent float64 `json:"utilizationPercent,omitempty"`
	Verdict            string  `json:"verdict,omitempty"`
	Note               string  `json:"note,omitempty"`
	Command            string  `json:"command,omitempty"`
}

// MetricInfo is a reported metric or live metric.
type MetricInfo struct {
	Key     string  `json:"key"`
	Label   string  `json:"label"`
	Value   float64 `json:"value"`
	Display string  `json:"display,omitempty"`
	State   string  `json:"state,omitempty"`
}

// FindingInfo mirrors plugin.Finding for JSON output.
type FindingInfo struct {
	Metric   string  `json:"metric"`
	Actual   float64 `json:"actual,omitempty"`
	ActualOK bool    `json:"actualOk,omitempty"`
	Expected string  `json:"expected"`
	Verdict  string  `json:"verdict"`
	RuleFrom string  `json:"ruleFrom,omitempty"`
	Message  string  `json:"message"`
}

// LogEntry is one structured log line.
type LogEntry struct {
	Time    string `json:"time"`
	Level   string `json:"level"`
	Message string `json:"message"`
}

// Summary is the run verdict block.
type Summary struct {
	Verdict              string  `json:"verdict"`
	Message              string  `json:"message,omitempty"`
	ChecksPassed         int     `json:"checksPassed"`
	ChecksFailed         int     `json:"checksFailed"`
	ChecksWarn           int     `json:"checksWarn"`
	ChecksError          int     `json:"checksError"`
	ChecksSkipped        int     `json:"checksSkipped,omitempty"`
	ChecksTotal          int     `json:"checksTotal"`
	ComputeErrors        int     `json:"computeErrors"`
	NodesTotal           int     `json:"nodesTotal"`
	NodesOnline          int     `json:"nodesOnline"`
	TotalDurationSeconds float64 `json:"totalDurationSeconds"`
	OverallProgress      float64 `json:"overallProgress"`
	ReportPath           string  `json:"reportPath,omitempty"`
}

// Store is the concurrency-safe holder of the snapshot and event fan-out.
type Store struct {
	mu      sync.RWMutex
	snap    Snapshot
	logs    []LogEntry
	maxLogs int
	subs    map[int]chan struct{}
	nextSub int
	now     func() time.Time
}

// NewStore creates a store initialised with scenario/profile metadata.
func NewStore(scenarioName, scenarioVersion, description, profile string) *Store {
	s := &Store{
		snap: Snapshot{
			SchemaVersion: "1",
			Scenario:      ScenarioInfo{Name: scenarioName, Version: scenarioVersion, Description: description},
			Profile:       profile,
			Summary:       Summary{Verdict: "PENDING"},
			Status:        Status{State: RunRunning},
		},
		maxLogs: 300,
		subs:    map[int]chan struct{}{},
		now:     time.Now,
	}
	return s
}

// SetRunID records the run identifier in the snapshot.
func (s *Store) SetRunID(id string) {
	s.Update(func(snap *Snapshot) { snap.RunID = id })
}

// Update mutates the snapshot under lock and notifies subscribers. The overall
// progress is derived from the check list after every mutation.
func (s *Store) Update(fn func(*Snapshot)) {
	s.mu.Lock()
	fn(&s.snap)
	s.snap.Status.UpdatedAt = s.now().Format(time.RFC3339Nano)
	if n := len(s.snap.Checks); n > 0 {
		var sum float64
		for _, c := range s.snap.Checks {
			switch c.State {
			case CheckDone:
				sum++
			case CheckRunning:
				sum += c.Progress
			}
		}
		s.snap.Summary.OverallProgress = sum / float64(n)
	}
	s.mu.Unlock()
	s.notify()
}

// Snapshot returns a deep copy of the current snapshot.
func (s *Store) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	data, _ := json.Marshal(s.snap)
	var cp Snapshot
	_ = json.Unmarshal(data, &cp)
	cp.Logs = append([]LogEntry(nil), s.logs...)
	return cp
}

// AddLog appends a log line and notifies subscribers.
func (s *Store) AddLog(level, msg string) {
	s.mu.Lock()
	s.logs = append(s.logs, LogEntry{Time: s.now().Format("15:04:05"), Level: level, Message: msg})
	if len(s.logs) > s.maxLogs {
		s.logs = s.logs[len(s.logs)-s.maxLogs:]
	}
	s.mu.Unlock()
	s.notify()
}

// Logf appends a formatted log line.
func (s *Store) Logf(level, format string, args ...any) {
	s.AddLog(level, fmt.Sprintf(format, args...))
}

// Subscribe returns a channel signalled on every change and a cancel func.
func (s *Store) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	s.mu.Lock()
	id := s.nextSub
	s.nextSub++
	s.subs[id] = ch
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		delete(s.subs, id)
		s.mu.Unlock()
	}
}

func (s *Store) notify() {
	s.mu.RLock()
	for _, ch := range s.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	s.mu.RUnlock()
}
