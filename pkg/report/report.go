// Package report renders the final run result as a versioned Markdown or JSON
// document and derives the process exit code. This is the single place where
// exit code mapping lives (architecture §6.3 step 5).
package report

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/plugin"
	"github.com/taylor840326/server-node-checker/pkg/state"
	"github.com/taylor840326/server-node-checker/pkg/version"
)

// SchemaVersion is the report document schema version.
const SchemaVersion = "1"

// ToolInfo describes the binary that produced the report.
type ToolInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
	Build   string `json:"buildDate,omitempty"`
	Go      string `json:"goVersion,omitempty"`
}

// ScenarioInfo identifies the scenario in the report.
type ScenarioInfo struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
}

// Report is the JSON report written to disk (or stdout).
type Report struct {
	SchemaVersion  string            `json:"schemaVersion"`
	RunID          string            `json:"runId"`
	Tool           ToolInfo          `json:"tool"`
	Scenario       ScenarioInfo      `json:"scenario"`
	Profile        string            `json:"profile"`
	StartedAt      string            `json:"startedAt"`
	FinishedAt     string            `json:"finishedAt"`
	DurationSecond float64           `json:"durationSeconds"`
	Verdict        string            `json:"verdict"`
	ExitCode       int               `json:"exitCode"`
	Summary        state.Summary     `json:"summary"`
	Nodes          []state.NodeInfo  `json:"nodes"`
	Checks         []state.CheckInfo `json:"checks"`
	Logs           []state.LogEntry  `json:"logs,omitempty"`
}

// ExitCode maps a run snapshot to the process exit code:
// 0 all checks PASS (WARN allowed), 1 any FAIL, 2 any ERROR / aborted / interrupted.
func ExitCode(snap state.Snapshot) int {
	if snap.Status.State == state.RunError || snap.Status.State == state.RunInterrupted {
		return 2
	}
	code := 0
	for _, c := range snap.Checks {
		switch plugin.Verdict(c.Verdict) {
		case plugin.Error:
			return 2
		case plugin.Fail:
			code = 1
		}
	}
	for _, c := range snap.Checks {
		if c.Error != "" && c.Verdict == "" {
			return 2
		}
	}
	return code
}

// OverallVerdict aggregates check verdicts into PASS / FAIL / ERROR.
func OverallVerdict(snap state.Snapshot) string {
	vs := make([]plugin.Verdict, 0, len(snap.Checks))
	for _, c := range snap.Checks {
		if c.Verdict != "" {
			vs = append(vs, plugin.Verdict(c.Verdict))
		}
	}
	w := plugin.Worst(vs...)
	switch w {
	case plugin.Error:
		return string(plugin.Error)
	case plugin.Fail:
		return string(plugin.Fail)
	case plugin.Warn, plugin.Pass:
		return string(plugin.Pass)
	}
	return string(plugin.Error)
}

// Build assembles a Report from the final snapshot.
func Build(snap state.Snapshot, runID string, startedAt, finishedAt time.Time) Report {
	v := version.Get()
	code := ExitCode(snap)
	verdict := OverallVerdict(snap)
	if snap.Status.State == state.RunError || snap.Status.State == state.RunInterrupted {
		verdict = string(plugin.Error)
		code = 2
	}
	summary := snap.Summary
	summary.Verdict = verdict
	summary.TotalDurationSeconds = finishedAt.Sub(startedAt).Seconds()
	if summary.TotalDurationSeconds < 0 {
		summary.TotalDurationSeconds = 0
	}
	return Report{
		SchemaVersion:  SchemaVersion,
		RunID:          runID,
		Tool:           ToolInfo{Name: "snc", Version: v.Version, Commit: v.Commit, Build: v.BuildDate, Go: v.GoVersion},
		Scenario:       ScenarioInfo{Name: snap.Scenario.Name, Version: snap.Scenario.Version, Description: snap.Scenario.Description},
		Profile:        snap.Profile,
		StartedAt:      startedAt.Format(time.RFC3339),
		FinishedAt:     finishedAt.Format(time.RFC3339),
		DurationSecond: summary.TotalDurationSeconds,
		Verdict:        verdict,
		ExitCode:       code,
		Summary:        summary,
		Nodes:          snap.Nodes,
		Checks:         snap.Checks,
		Logs:           snap.Logs,
	}
}

// Report formats accepted by --report-format. Markdown is the default.
const (
	FormatMarkdown = "markdown"
	FormatJSON     = "json"
	DefaultFormat  = FormatMarkdown
)

// NormalizeFormat validates a report format. Empty selects the default
// (markdown).
func NormalizeFormat(format string) (string, error) {
	f := strings.ToLower(strings.TrimSpace(format))
	if f == "" {
		return DefaultFormat, nil
	}
	switch f {
	case FormatMarkdown, FormatJSON:
		return f, nil
	default:
		return "", fmt.Errorf("invalid report format %q (want markdown or json)", format)
	}
}

// DefaultName returns the default report filename for a scenario and format.
func DefaultName(scenario string, now time.Time, format string) string {
	ext := ".md"
	if n, err := NormalizeFormat(format); err == nil && n == FormatJSON {
		ext = ".json"
	}
	return fmt.Sprintf("snc-%s-%s%s", scenario, now.Format("20060102-150405"), ext)
}

// ResolveOutputPath interprets --output: "" => default in cwd; "-" => stdout
// (returned as "-"); a directory or a path ending in "/" => default name in
// that directory; otherwise the path as given.
func ResolveOutputPath(output, scenario string, now time.Time, format string) string {
	name := DefaultName(scenario, now, format)
	if output == "" {
		return name
	}
	if output == "-" {
		return "-"
	}
	if strings.HasSuffix(output, "/") || strings.HasSuffix(output, string(os.PathSeparator)) {
		return filepath.Join(output, name)
	}
	if st, err := os.Stat(output); err == nil && st.IsDir() {
		return filepath.Join(output, name)
	}
	return output
}

// Render serialises the report in the selected format.
func Render(format string, r Report) ([]byte, error) {
	f, err := NormalizeFormat(format)
	if err != nil {
		return nil, err
	}
	if f == FormatJSON {
		data, err := json.MarshalIndent(r, "", "  ")
		if err != nil {
			return nil, err
		}
		return append(data, '\n'), nil
	}
	return []byte(Markdown(r)), nil
}

// WriteJSON writes the report atomically to path (0644), or to stdout when
// path is "-". Returns the path written ("-" for stdout).
func WriteJSON(path string, r Report) (string, error) {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", err
	}
	data = append(data, '\n')
	return writeReportData(path, data)
}

// WriteMarkdown writes the Markdown report atomically to path (0644), or to
// stdout when path is "-". Returns the path written ("-" for stdout).
func WriteMarkdown(path string, r Report) (string, error) {
	return WriteReport(path, FormatMarkdown, r)
}

// WriteReport writes the report in the selected format.
func WriteReport(path, format string, r Report) (string, error) {
	data, err := Render(format, r)
	if err != nil {
		return "", err
	}
	return writeReportData(path, data)
}

func writeReportData(path string, data []byte) (string, error) {
	if path == "-" {
		if _, err := os.Stdout.Write(data); err != nil {
			return "", err
		}
		return "-", nil
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("create report directory: %w", err)
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".snc-report-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return "", err
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		os.Remove(tmpName)
		return "", err
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return "", err
	}
	return path, nil
}

// FailureLines returns terminal lines for every FAIL/ERROR check. The lines
// are written to stderr in real time (non-TUI) and replayed at the end of a
// run. SummaryText remains the stdout/stderr summary.
func FailureLines(r Report) []string {
	var lines []string
	for _, c := range r.Checks {
		lines = append(lines, FailureLinesForCheck(c)...)
	}
	return lines
}

// FailureLinesForCheck returns terminal lines for one FAIL or ERROR check.
func FailureLinesForCheck(c state.CheckInfo) []string {
	verdict := strings.ToUpper(c.Verdict)
	if verdict != string(plugin.Fail) && verdict != string(plugin.Error) {
		return nil
	}
	reason := checkFailureReason(c, verdict)
	name := nonEmpty(c.Name, c.ID)
	if c.ID != "" && c.Name != "" && c.ID != c.Name {
		return []string{fmt.Sprintf("[%s] %s (%s): %s", verdict, name, c.ID, reason)}
	}
	return []string{fmt.Sprintf("[%s] %s: %s", verdict, name, reason)}
}

func checkFailureReason(c state.CheckInfo, verdict string) string {
	if verdict == string(plugin.Error) && strings.TrimSpace(c.Error) != "" {
		return strings.TrimSpace(c.Error)
	}
	first := ""
	total := 0
	for _, f := range c.Findings {
		if strings.ToUpper(f.Verdict) != verdict {
			continue
		}
		msg := strings.TrimSpace(f.Message)
		if msg == "" {
			msg = f.Metric
		}
		if msg == "" {
			continue
		}
		total++
		if first == "" {
			first = msg
		}
	}
	if first != "" {
		first = strings.SplitN(first, "\n", 2)[0]
		if total > 1 {
			return fmt.Sprintf("%s (+%d more; see report)", first, total-1)
		}
		return first
	}
	if strings.TrimSpace(c.Message) != "" {
		return strings.TrimSpace(c.Message)
	}
	if strings.TrimSpace(c.Error) != "" {
		return strings.TrimSpace(c.Error)
	}
	return "check failed"
}

// SummaryText renders the human-readable terminal summary.
func SummaryText(r Report) string {
	var b strings.Builder
	status := r.Verdict
	if r.ExitCode == 2 {
		status = "ERROR"
	}
	fmt.Fprintf(&b, "snc run %s  scenario=%s  profile=%s  verdict=%s  exit=%d\n", r.RunID, r.Scenario.Name, r.Profile, status, r.ExitCode)
	fmt.Fprintf(&b, "duration %s  nodes %d/%d online  compute errors %d\n",
		(time.Duration(r.DurationSecond * float64(time.Second))).Round(time.Second), r.Summary.NodesOnline, r.Summary.NodesTotal, r.Summary.ComputeErrors)
	for _, c := range r.Checks {
		fmt.Fprintf(&b, "  %-14s %-5s %s", c.ID, nonEmpty(c.Verdict, "PENDING"), c.Name)
		if c.DurationSeconds > 0 {
			fmt.Fprintf(&b, "  (%s)", (time.Duration(c.DurationSeconds * float64(time.Second))).Round(time.Second))
		}
		if c.Error != "" {
			fmt.Fprintf(&b, "  error: %s", c.Error)
		}
		b.WriteString("\n")
		for _, f := range c.Findings {
			if f.Verdict == string(plugin.Pass) {
				continue
			}
			fmt.Fprintf(&b, "      - %s: %s\n", f.Verdict, f.Message)
		}
	}
	if r.Summary.ReportPath != "" {
		fmt.Fprintf(&b, "report: %s\n", r.Summary.ReportPath)
	}
	return b.String()
}

func nonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
