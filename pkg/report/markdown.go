package report

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/plugin"
	"github.com/taylor840326/server-node-checker/pkg/state"
)

// MarkdownReportMarker identifies Markdown reports written by snc. The clean
// legacy scan uses it to avoid touching unrelated user files.
const MarkdownReportMarker = "<!-- snc-report schema=1"

// Markdown renders the complete report as Markdown. It carries the same
// facts as the JSON report: run metadata, summary, nodes, every check's
// metrics/findings/evidence/pairs/node verdicts, and logs.
func Markdown(r Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s run=%s -->\n", MarkdownReportMarker, mdCell(r.RunID))
	fmt.Fprintf(&b, "# snc Inspection Report\n\n")

	fmt.Fprintf(&b, "## Overview\n\n")
	fmt.Fprintf(&b, "| Field | Value |\n| --- | --- |\n")
	mdKV(&b, "Run ID", r.RunID)
	mdKV(&b, "Scenario", fmt.Sprintf("%s %s", r.Scenario.Name, r.Scenario.Version))
	mdKV(&b, "Description", r.Scenario.Description)
	mdKV(&b, "Profile", r.Profile)
	mdKV(&b, "Verdict", nonEmpty(r.Verdict, "-"))
	mdKV(&b, "Exit code", strconv.Itoa(r.ExitCode))
	mdKV(&b, "Started at", r.StartedAt)
	mdKV(&b, "Finished at", r.FinishedAt)
	mdKV(&b, "Duration", mdDuration(r.DurationSecond))
	mdKV(&b, "Tool", strings.TrimSpace(fmt.Sprintf("%s %s (commit %s, built %s, %s)",
		r.Tool.Name, r.Tool.Version, nonEmpty(r.Tool.Commit, "-"), nonEmpty(r.Tool.Build, "-"), nonEmpty(r.Tool.Go, "-"))))
	if r.Summary.ReportPath != "" {
		mdKV(&b, "Report path", r.Summary.ReportPath)
	}
	b.WriteString("\n")

	fmt.Fprintf(&b, "## Summary\n\n")
	fmt.Fprintf(&b, "| Metric | Value |\n| --- | --- |\n")
	mdKV(&b, "Checks total", strconv.Itoa(r.Summary.ChecksTotal))
	mdKV(&b, "Checks passed", strconv.Itoa(r.Summary.ChecksPassed))
	mdKV(&b, "Checks failed", strconv.Itoa(r.Summary.ChecksFailed))
	mdKV(&b, "Checks warn", strconv.Itoa(r.Summary.ChecksWarn))
	mdKV(&b, "Checks error", strconv.Itoa(r.Summary.ChecksError))
	mdKV(&b, "Checks skipped", strconv.Itoa(r.Summary.ChecksSkipped))
	mdKV(&b, "Nodes online", fmt.Sprintf("%d/%d", r.Summary.NodesOnline, r.Summary.NodesTotal))
	mdKV(&b, "Compute errors", strconv.Itoa(r.Summary.ComputeErrors))
	mdKV(&b, "Total duration", mdDuration(r.Summary.TotalDurationSeconds))
	mdKV(&b, "Overall progress", fmt.Sprintf("%.1f%%", r.Summary.OverallProgress*100))
	b.WriteString("\n")

	fmt.Fprintf(&b, "## Nodes\n\n")
	if len(r.Nodes) == 0 {
		b.WriteString("_No nodes._\n\n")
	} else {
		fmt.Fprintf(&b, "| Name | Role | Address | State | Platform | Verdict | Check | Message | NICs |\n")
		fmt.Fprintf(&b, "| --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
		for _, n := range r.Nodes {
			nics := mdNICs(n.Nics)
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s | %s | %s |\n",
				mdCell(n.Name), mdCell(n.Role), mdCell(n.Address), mdCell(n.State), mdCell(n.Platform),
				mdCell(nonEmpty(n.Verdict, "-")), mdCell(nonEmpty(n.CurrentCheck, "-")),
				mdCell(nonEmpty(n.Message, "-")), mdCell(nics))
		}
		b.WriteString("\n")
	}

	fmt.Fprintf(&b, "## Checks\n\n")
	if len(r.Checks) == 0 {
		b.WriteString("_No checks._\n\n")
	}
	for i, c := range r.Checks {
		mdCheck(&b, i+1, c)
	}

	if len(r.Logs) > 0 {
		fmt.Fprintf(&b, "## Logs\n\n")
		fmt.Fprintf(&b, "| Time | Level | Message |\n| --- | --- | --- |\n")
		for _, l := range r.Logs {
			fmt.Fprintf(&b, "| %s | %s | %s |\n", mdCell(l.Time), mdCell(l.Level), mdCell(l.Message))
		}
		b.WriteString("\n")
	}
	return b.String()
}

func mdCheck(b *strings.Builder, num int, c state.CheckInfo) {
	fmt.Fprintf(b, "### %d. %s (`%s`)\n\n", num, nonEmpty(c.Name, c.ID), nonEmpty(c.ID, "-"))
	fmt.Fprintf(b, "| Field | Value |\n| --- | --- |\n")
	mdKV(b, "ID", c.ID)
	mdKV(b, "Plugin", c.Plugin)
	mdKV(b, "Category", c.Category)
	mdKV(b, "State", c.State)
	mdKV(b, "Verdict", nonEmpty(c.Verdict, "-"))
	mdKV(b, "Progress", fmt.Sprintf("%.1f%%", c.Progress*100))
	if c.DurationSeconds > 0 {
		mdKV(b, "Duration", mdDuration(c.DurationSeconds))
	}
	if c.StartedAt != "" {
		mdKV(b, "Started at", c.StartedAt)
	}
	if c.FinishedAt != "" {
		mdKV(b, "Finished at", c.FinishedAt)
	}
	if c.Method != "" {
		mdKV(b, "Method", c.Method)
	}
	if c.Message != "" {
		mdKV(b, "Message", c.Message)
	}
	if c.Error != "" {
		mdKV(b, "Error", c.Error)
	}
	if c.ThresholdPercent > 0 {
		mdKV(b, "Threshold", fmt.Sprintf("%.1f%%", c.ThresholdPercent))
	}
	if len(c.NICs) > 0 {
		mdKV(b, "NICs", strings.Join(c.NICs, ", "))
	}
	b.WriteString("\n")

	if strings.TrimSpace(c.Evidence) != "" {
		fmt.Fprintf(b, "#### Evidence\n\n")
		mdCodeBlock(b, c.Evidence)
		b.WriteString("\n")
	}

	if len(c.Metrics) > 0 {
		fmt.Fprintf(b, "#### Metrics\n\n")
		fmt.Fprintf(b, "| Key | Label | Value | Display | State |\n| --- | --- | --- | --- | --- |\n")
		for _, m := range c.Metrics {
			display := m.Display
			if display == "" {
				display = fmt.Sprintf("%.2f", m.Value)
			}
			fmt.Fprintf(b, "| %s | %s | %s | %s | %s |\n",
				mdCell(m.Key), mdCell(m.Label), mdNum(m.Value), mdCell(display), mdCell(m.State))
		}
		b.WriteString("\n")
	}

	if len(c.Findings) > 0 {
		fmt.Fprintf(b, "#### Findings\n\n")
		fmt.Fprintf(b, "| Verdict | Metric | Actual | Expected | Message | Rule |\n| --- | --- | --- | --- | --- | --- |\n")
		for _, f := range c.Findings {
			actual := "-"
			if f.ActualOK {
				actual = mdNum(f.Actual)
			}
			fmt.Fprintf(b, "| %s | %s | %s | %s | %s | %s |\n",
				mdCell(f.Verdict), mdCell(f.Metric), actual, mdCell(f.Expected), mdCell(f.Message), mdCell(f.RuleFrom))
		}
		b.WriteString("\n")
	}

	if len(c.NodeVerdicts) > 0 {
		fmt.Fprintf(b, "#### Node verdicts\n\n")
		fmt.Fprintf(b, "| Node | Verdict | Message |\n| --- | --- | --- |\n")
		for _, n := range sortedMapKeys(c.NodeVerdicts) {
			fmt.Fprintf(b, "| %s | %s | %s |\n", mdCell(n), mdCell(c.NodeVerdicts[n]), mdCell(c.NodeMessages[n]))
		}
		b.WriteString("\n")
	}

	if len(c.Pairs) > 0 {
		fmt.Fprintf(b, "#### Pairwise tests\n\n")
		fmt.Fprintf(b, "| # | Source NIC | Client NIC | Server NIC | Client | Server | From | To | Direction | Sum Mbps | Baseline Mbps | Utilization %% | Verdict | Note |\n")
		fmt.Fprintf(b, "| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
		for _, p := range c.Pairs {
			dir := "forward"
			if p.Reverse {
				dir = "reverse"
			}
			fmt.Fprintf(b, "| %d | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |\n",
				p.Index, mdCell(p.NIC), mdCell(nonEmpty(p.ClientNIC, p.NIC)), mdCell(nonEmpty(p.ServerNIC, p.NIC)),
				mdCell(p.Client), mdCell(p.Server), mdCell(p.From), mdCell(p.To), dir,
				mdNum(p.SumMbps), mdNum(p.BaselineMbps), mdNum(p.UtilizationPercent),
				mdCell(nonEmpty(p.Verdict, p.State)), mdCell(p.Note))
		}
		b.WriteString("\n")
		for _, p := range c.Pairs {
			if strings.TrimSpace(p.Command) != "" {
				fmt.Fprintf(b, "- Pair %d command: `%s`\n", p.Index, strings.ReplaceAll(strings.TrimSpace(p.Command), "`", "'"))
			}
		}
		b.WriteString("\n")
	}
}

func mdKV(b *strings.Builder, key, value string) {
	fmt.Fprintf(b, "| %s | %s |\n", mdCell(key), mdCell(nonEmpty(value, "-")))
}

func mdCell(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "|", "\\|")
	s = strings.ReplaceAll(s, "\n", "<br>")
	if s == "" {
		return "-"
	}
	return s
}

func mdNum(v float64) string {
	if v == 0 {
		return "0"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func mdDuration(seconds float64) string {
	if seconds < 0 {
		seconds = 0
	}
	return (time.Duration(seconds * float64(time.Second))).Round(time.Second).String()
}

func mdNICs(nics map[string]string) string {
	if len(nics) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(nics))
	for _, k := range sortedMapKeys(nics) {
		parts = append(parts, k+"="+nics[k])
	}
	return strings.Join(parts, ", ")
}

func mdCodeBlock(b *strings.Builder, text string) {
	fence := "```"
	for strings.Contains(text, fence) {
		fence += "`"
	}
	fmt.Fprintf(b, "%s\n%s\n%s\n", fence, strings.TrimRight(text, "\n"), fence)
}

func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}

// Keep plugin imported for verdict constants used by callers/tests.
var _ = plugin.Pass
