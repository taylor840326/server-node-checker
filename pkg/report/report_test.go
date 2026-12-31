package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/state"
)

func snapWith(checks ...state.CheckInfo) state.Snapshot {
	return state.Snapshot{
		Scenario: state.ScenarioInfo{Name: "example", Version: "1.0.0"},
		Profile:  "fast",
		Status:   state.Status{State: state.RunPassed},
		Checks:   checks,
	}
}

func TestExitCode(t *testing.T) {
	cases := []struct {
		name string
		snap state.Snapshot
		want int
	}{
		{"all pass", snapWith(state.CheckInfo{ID: "a", Verdict: "PASS"}), 0},
		{"warn allowed", snapWith(state.CheckInfo{ID: "a", Verdict: "WARN"}), 0},
		{"empty", snapWith(), 0},
		{"fail", snapWith(state.CheckInfo{ID: "a", Verdict: "PASS"}, state.CheckInfo{ID: "b", Verdict: "FAIL"}), 1},
		{"error wins over fail", snapWith(state.CheckInfo{ID: "a", Verdict: "FAIL"}, state.CheckInfo{ID: "b", Verdict: "ERROR"}), 2},
		{"run error", func() state.Snapshot {
			s := snapWith(state.CheckInfo{ID: "a", Verdict: "PASS"})
			s.Status.State = state.RunError
			return s
		}(), 2},
		{"interrupted", func() state.Snapshot {
			s := snapWith()
			s.Status.State = state.RunInterrupted
			return s
		}(), 2},
		{"check error field", snapWith(state.CheckInfo{ID: "a", Error: "boom"}), 2},
	}
	for _, c := range cases {
		if got := ExitCode(c.snap); got != c.want {
			t.Errorf("%s: ExitCode = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestOverallVerdict(t *testing.T) {
	cases := []struct {
		checks []state.CheckInfo
		want   string
	}{
		{nil, "ERROR"},
		{[]state.CheckInfo{{Verdict: "PASS"}, {Verdict: "WARN"}}, "PASS"},
		{[]state.CheckInfo{{Verdict: "PASS"}, {Verdict: "FAIL"}}, "FAIL"},
		{[]state.CheckInfo{{Verdict: "FAIL"}, {Verdict: "ERROR"}}, "ERROR"},
	}
	for _, c := range cases {
		if got := OverallVerdict(snapWith(c.checks...)); got != c.want {
			t.Errorf("OverallVerdict(%+v) = %q, want %q", c.checks, got, c.want)
		}
	}
}

func TestBuild(t *testing.T) {
	start := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	end := start.Add(90 * time.Second)
	snap := snapWith(state.CheckInfo{ID: "cpu", Name: "CPU Stress", Verdict: "FAIL", DurationSeconds: 60})
	snap.Scenario.Description = "desc"
	r := Build(snap, "run-1", start, end)
	if r.SchemaVersion != SchemaVersion || r.RunID != "run-1" {
		t.Errorf("header = %+v", r)
	}
	if r.Verdict != "FAIL" || r.ExitCode != 1 {
		t.Errorf("verdict/exit = %q/%d", r.Verdict, r.ExitCode)
	}
	if r.DurationSecond != 90 || r.Summary.TotalDurationSeconds != 90 {
		t.Errorf("durations = %v/%v", r.DurationSecond, r.Summary.TotalDurationSeconds)
	}
	if r.Tool.Name != "snc" {
		t.Errorf("tool = %+v", r.Tool)
	}
	if r.StartedAt != start.Format(time.RFC3339) {
		t.Errorf("startedAt = %q", r.StartedAt)
	}
	// Interrupted runs are forced to ERROR / exit 2.
	snap.Status.State = state.RunInterrupted
	r = Build(snap, "run-2", start, end)
	if r.Verdict != "ERROR" || r.ExitCode != 2 {
		t.Errorf("interrupted: verdict=%q exit=%d", r.Verdict, r.ExitCode)
	}
}

func TestResolveOutputPath(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	if got := ResolveOutputPath("", "example", now, ""); got != "snc-example-20261225-100000.md" {
		t.Errorf("default = %q", got)
	}
	if got := ResolveOutputPath("", "example", now, FormatJSON); got != "snc-example-20261225-100000.json" {
		t.Errorf("json default = %q", got)
	}
	if got := ResolveOutputPath("-", "example", now, ""); got != "-" {
		t.Errorf("stdout = %q", got)
	}
	dir := t.TempDir()
	if got := ResolveOutputPath(dir+"/", "example", now, ""); got != filepath.Join(dir, "snc-example-20261225-100000.md") {
		t.Errorf("dir slash = %q", got)
	}
	if got := ResolveOutputPath(dir, "example", now, FormatJSON); got != filepath.Join(dir, "snc-example-20261225-100000.json") {
		t.Errorf("existing dir = %q", got)
	}
	if got := ResolveOutputPath(filepath.Join(dir, "out.json"), "example", now, ""); got != filepath.Join(dir, "out.json") {
		t.Errorf("explicit file = %q", got)
	}
	if _, err := NormalizeFormat("yaml"); err == nil {
		t.Errorf("yaml format should be rejected")
	}
}

func TestWriteJSON(t *testing.T) {
	r := Report{SchemaVersion: "1", RunID: "x", Verdict: "PASS"}
	path := filepath.Join(t.TempDir(), "nested", "report.json")
	got, err := WriteJSON(path, r)
	if err != nil || got != path {
		t.Fatalf("WriteJSON: %q, %v", got, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var back Report
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatalf("report is not valid JSON: %v", err)
	}
	if back.RunID != "x" || back.Verdict != "PASS" {
		t.Errorf("roundtrip = %+v", back)
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o644 {
		t.Errorf("perm = %o", st.Mode().Perm())
	}
	// No temp files left behind.
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("unexpected leftovers: %v", entries)
	}
}

func TestSummaryText(t *testing.T) {
	r := Report{
		RunID: "run-1", Scenario: ScenarioInfo{Name: "example"}, Profile: "fast",
		Verdict: "FAIL", ExitCode: 1, DurationSecond: 60,
		Summary: state.Summary{NodesOnline: 3, NodesTotal: 3, ReportPath: "r.json"},
		Checks: []state.CheckInfo{{
			ID: "cpu", Name: "CPU Stress", Verdict: "FAIL", DurationSeconds: 60,
			Findings: []state.FindingInfo{
				{Metric: "compute_errors", Verdict: "FAIL", Message: "compute_errors = 2 (expected == 0)"},
				{Metric: "x", Verdict: "PASS", Message: "should be hidden"},
			},
		}},
	}
	out := SummaryText(r)
	for _, want := range []string{"verdict=FAIL", "exit=1", "cpu", "compute_errors = 2", "report: r.json"} {
		if !strings.Contains(out, want) {
			t.Errorf("summary missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "should be hidden") {
		t.Errorf("PASS findings should not be printed:\n%s", out)
	}
	// Exit code 2 is rendered as ERROR regardless of stored verdict.
	r.ExitCode = 2
	if out := SummaryText(r); !strings.Contains(out, "verdict=ERROR") {
		t.Errorf("exit 2 should show ERROR:\n%s", out)
	}
}

func TestMarkdownReport(t *testing.T) {
	r := Report{
		SchemaVersion: SchemaVersion, RunID: "run-<1>", Scenario: ScenarioInfo{Name: "example", Version: "1.0.0"},
		Profile: "fast", Verdict: "FAIL", ExitCode: 1, DurationSecond: 60,
		Checks: []state.CheckInfo{{
			ID: "cpu", Name: "CPU Stress", Verdict: "FAIL", DurationSeconds: 60,
			Evidence: "kernel | pipe", Metrics: []state.MetricInfo{{Key: "usage", Value: 12.345, Display: "12.3%", State: "done"}},
			Findings: []state.FindingInfo{{Metric: "compute_errors", Verdict: "FAIL", Actual: 2, ActualOK: true, Expected: "== 0", Message: "two | errors"}},
			Pairs:    []state.PairInfo{{Index: 1, NIC: "bond0", ClientNIC: "bond0", ServerNIC: "eth1.3100", From: "a", To: "b", SumMbps: 95000, UtilizationPercent: 95, Verdict: "PASS"}},
		}},
	}
	md := Markdown(r)
	for _, want := range []string{MarkdownReportMarker, "run=run-<1>", "| cpu |", "two \\| errors", "kernel | pipe", "bond0", "eth1.3100"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q:\n%s", want, md)
		}
	}
	data, err := Render(FormatJSON, r)
	if err != nil || !json.Valid(data) {
		t.Errorf("Render json: %v %q", err, data)
	}
	path := filepath.Join(t.TempDir(), "nested", "report.md")
	if got, err := WriteMarkdown(path, r); err != nil || got != path {
		t.Fatalf("WriteMarkdown: %q, %v", got, err)
	}
	if data, err := os.ReadFile(path); err != nil || !strings.HasPrefix(string(data), MarkdownReportMarker) {
		t.Errorf("markdown file: %v", err)
	}
}

func TestFailureLines(t *testing.T) {
	r := Report{Checks: []state.CheckInfo{
		{ID: "ok", Name: "OK", Verdict: "PASS"},
		{ID: "warn", Name: "Warn", Verdict: "WARN"},
		{ID: "amd-numa", Name: "Amd-numa", Verdict: "WARN"},
		{ID: "cpu", Name: "CPU Stress", Verdict: "FAIL", Findings: []state.FindingInfo{
			{Metric: "a", Verdict: "FAIL", Message: "first failure"},
			{Metric: "b", Verdict: "FAIL", Message: "second failure"},
		}},
		{ID: "err", Name: "Error Check", Verdict: "ERROR", Error: "boom"},
	}}
	lines := FailureLines(r)
	if len(lines) != 2 {
		t.Fatalf("lines = %v", lines)
	}
	if !strings.Contains(lines[0], "[FAIL] CPU Stress (cpu): first failure (+1 more") || !strings.Contains(lines[1], "[ERROR] Error Check (err): boom") {
		t.Errorf("lines = %v", lines)
	}
	if got := FailureLinesForCheck(r.Checks[0]); len(got) != 0 {
		t.Errorf("pass should have no failure lines: %v", got)
	}
}
