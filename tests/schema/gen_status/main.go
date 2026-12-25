// Command gen_status writes a fully populated status snapshot to stdout so
// that CI can validate it against docs/architecture/schemas/status.schema.json.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/state"
)

func main() {
	st := state.NewStore("example", "1.0.0", "Example storage node pre-deployment hardware validation", "fast")
	st.SetRunID("run-20260101-000000")
	now := time.Now().UTC().Format(time.RFC3339)
	eta := 1234.5
	exit := 0
	st.Update(func(s *state.Snapshot) {
		s.Status = state.Status{
			State: state.RunPassed, Message: "All checks passed",
			StartedAt: now, UpdatedAt: now, ElapsedSeconds: 3600, EtaSeconds: &eta, ExitCode: &exit,
		}
		s.Nodes = []state.NodeInfo{{
			Name: "snc-01", Address: "10.24.8.11", Role: "control", State: "online",
			CheckState: state.CheckDone, Progress: 1, Verdict: "PASS", Message: "all rules passed",
			Platform: "linux/amd64", Labels: map[string]string{"rack": "r1"},
		}}
		s.Checks = []state.CheckInfo{{
			ID: "cpu", Name: "CPU Stress", Plugin: "cpu", Category: "cpu",
			Method: "stress-ng --cpu 0 --cpu-method all --metrics-brief --timeout 1h",
			State:  state.CheckDone, Verdict: "PASS", Progress: 1,
			DurationSeconds: 3600, ElapsedSeconds: 3600, StartedAt: now, FinishedAt: now,
			Message: "all rules passed", Evidence: "/proc/stat sampled",
			Metrics: []state.MetricInfo{{Key: "cpu_busy_percent", Label: "CPU busy", Value: 99.4, Display: "99.4%"}},
			Findings: []state.FindingInfo{{
				Metric: "compute_errors", Actual: 0, ActualOK: true, Expected: "== 0",
				Verdict: "PASS", RuleFrom: "default", Message: "compute_errors 0 (expected == 0) PASS",
			}},
			NodeVerdicts: map[string]string{"snc-01": "PASS"},
			NodeMessages: map[string]string{"snc-01": "all rules passed"},
		}}
		s.Summary = state.Summary{
			Verdict: "PASS", Message: "All checks passed",
			ChecksPassed: 1, ChecksTotal: 1, ComputeErrors: 0,
			NodesTotal: 1, NodesOnline: 1, TotalDurationSeconds: 3600,
			OverallProgress: 1, ReportPath: "snc-example-20260101-000000.json",
		}
	})
	st.AddLog("INFO", "run finished")
	st.Update(func(s *state.Snapshot) { s.Logs = append([]state.LogEntry(nil), s.Logs...) })
	snap := st.Snapshot()
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(snap); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
