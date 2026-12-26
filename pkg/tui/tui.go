// Package tui renders the live terminal console (bubbletea + lipgloss).
//
// The TUI is a pure view over state.Store: the runner never knows it exists.
// Keys: q / Ctrl-C cancel (with confirmation), l logs, ? help.
package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/taylor840326/server-node-checker/pkg/state"
)

var (
	styleBold   = lipgloss.NewStyle().Bold(true)
	styleDim    = lipgloss.NewStyle().Faint(true)
	styleCyan   = lipgloss.NewStyle().Foreground(lipgloss.Color("39"))
	styleGreen  = lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
	styleRed    = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	styleYellow = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	stylePurple = lipgloss.NewStyle().Foreground(lipgloss.Color("141"))
)

// Model is the bubbletea model.
type Model struct {
	store  *state.Store
	cancel context.CancelFunc
	snap   state.Snapshot
	w, h   int

	showLogs bool
	showHelp bool
	confirm  bool
}

// New creates the TUI model bound to a store.
func New(store *state.Store, cancel context.CancelFunc) *Model {
	return &Model{store: store, cancel: cancel, w: 100, h: 30, snap: store.Snapshot()}
}

// Program wraps tea.Program so callers can release/restore the terminal
// around an interactive prompt (the sudo password prompt).
type Program struct {
	p *tea.Program
}

// NewProgram builds the bubbletea program (alternate screen).
func NewProgram(store *state.Store, cancel context.CancelFunc) *Program {
	m := New(store, cancel)
	return &Program{p: tea.NewProgram(m, tea.WithAltScreen())}
}

// Run blocks until the TUI exits.
func (p *Program) Run() error {
	_, err := p.p.Run()
	return err
}

// Quit asks the program to exit.
func (p *Program) Quit() { p.p.Quit() }

// ReleaseTerminal restores the terminal temporarily.
func (p *Program) ReleaseTerminal() { _ = p.p.ReleaseTerminal() }

// RestoreTerminal re-enters the alternate screen after a prompt.
func (p *Program) RestoreTerminal() { _ = p.p.RestoreTerminal() }

type tickMsg struct{}

func tickCmd() tea.Cmd {
	return tea.Tick(500*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd { return tickCmd() }

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		return m, nil

	case tickMsg:
		m.snap = m.store.Snapshot()
		if m.snap.Status.State != state.RunRunning {
			m.confirm = false
			return m, tea.Quit
		}
		return m, tickCmd()

	case tea.KeyMsg:
		key := msg.String()
		if m.confirm {
			switch key {
			case "y", "Y", "enter":
				m.confirm = false
				if m.cancel != nil {
					m.cancel()
				}
				return m, tea.Quit
			case "n", "N", "esc", "q", "ctrl+c":
				m.confirm = false
			}
			return m, nil
		}
		switch key {
		case "q", "ctrl+c":
			if m.snap.Status.State == state.RunRunning {
				m.confirm = true
				return m, nil
			}
			return m, tea.Quit
		case "l":
			m.showLogs = !m.showLogs
		case "?":
			m.showHelp = !m.showHelp
		case "esc":
			m.showHelp = false
		}
	}
	return m, nil
}

func colorForState(s string) lipgloss.Style {
	switch s {
	case state.CheckRunning:
		return styleCyan
	case state.CheckDone:
		return styleGreen
	default:
		return styleDim
	}
}

func colorForVerdict(v string) lipgloss.Style {
	switch v {
	case "PASS":
		return styleGreen
	case "FAIL", "ERROR":
		return styleRed
	case "WARN":
		return styleYellow
	default:
		return styleDim
	}
}

func bar(pct float64, width int) string {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	filled := int(pct / 100 * float64(width))
	if filled > width {
		filled = width
	}
	return styleCyan.Render(strings.Repeat("█", filled)) + styleDim.Render(strings.Repeat("░", width-filled))
}

func truncate(s string, w int) string {
	r := []rune(s)
	if w <= 0 || len(r) <= w {
		return s
	}
	if w <= 1 {
		return "…"
	}
	return string(r[:w-1]) + "…"
}

// View implements tea.Model.
func (m *Model) View() string {
	s := m.snap
	var b strings.Builder
	w := m.w
	if w < 40 {
		w = 40
	}

	// Header.
	title := styleBold.Render("◆ snc") + " · Server Node Checker" +
		styleDim.Render("   run ") + s.RunID +
		styleDim.Render("   scenario ") + s.Scenario.Name +
		styleDim.Render(" · ") + s.Profile
	b.WriteString(title + "\n")

	// Status line.
	st := s.Status
	stateStyle := colorForVerdict(st.State)
	if st.State == state.RunRunning {
		stateStyle = styleCyan
	}
	overall := s.Summary.OverallProgress
	eta := 0.0
	if st.EtaSeconds != nil {
		eta = *st.EtaSeconds
	}
	line := stateStyle.Bold(true).Render(strings.ToUpper(st.State)) + "  " +
		bar(overall*100, 24) + fmt.Sprintf(" %3.0f%%", overall*100) +
		styleDim.Render("   elapsed ") + fmtClock(st.ElapsedSeconds) +
		styleDim.Render("   remaining ") + fmtClock(eta)
	if st.Message != "" {
		line += styleDim.Render("   " + truncate(st.Message, w-10))
	}
	b.WriteString(line + "\n\n")

	// Checks.
	b.WriteString(styleBold.Render("CHECKS") + "\n")
	for _, c := range s.Checks {
		stStyle := colorForRunState(c.State)
		stateTxt := map[string]string{
			state.CheckRunning: "RUN ", state.CheckDone: "DONE",
			state.CheckPending: "PEND",
		}[c.State]
		if stateTxt == "" {
			stateTxt = "?   "
		}
		left := stStyle.Render(stateTxt) + "  " + styleBold.Render(padRight(c.Name, 22))
		switch c.State {
		case state.CheckRunning:
			left += " " + bar(c.Progress*100, 16) + fmt.Sprintf(" %3.0f%%  ", c.Progress*100) + fmtClock(c.RemainingSeconds) + " left"
			if len(c.Pairs) > 0 {
				if c.Message != "" {
					left += styleDim.Render("  " + truncate(c.Message, w-70))
				}
			} else if ev := evidenceShort(c); ev != "" {
				left += styleDim.Render("  " + truncate(ev, w-70))
			}
		case state.CheckDone:
			v := c.Verdict
			if v == "" {
				v = "PASS"
			}
			pass := 0
			for _, nv := range c.NodeVerdicts {
				if nv == "PASS" {
					pass++
				}
			}
			left += " " + colorForVerdict(v).Bold(true).Render(v) +
				styleDim.Render(fmt.Sprintf("  %s  %d/%d nodes", fmtClock(c.DurationSeconds), pass, len(s.Nodes)))
			if len(c.Pairs) > 0 {
				left += styleDim.Render("  " + pairSummary(c))
			} else if ev := evidenceShort(c); ev != "" {
				left += styleDim.Render("  " + truncate(ev, w-70))
			}
		case state.CheckPending:
			left += " " + styleDim.Render(fmt.Sprintf("%s · %d node(s)", fmtClock(c.DurationSeconds), len(s.Nodes)))
		}
		b.WriteString(left + "\n")
	}

	// Nodes.
	b.WriteString("\n" + styleBold.Render("NODES") + "\n")
	for _, n := range s.Nodes {
		role := n.Role
		if role == "" {
			role = "worker"
		}
		ns := styleDim
		if n.State == "online" || n.State == "running" {
			ns = styleCyan
		}
		row := "  " + padRight(n.Name, 18) + styleDim.Render(padRight(role, 9)) + padRight(n.Address, 18) +
			ns.Render(padRight(n.State, 9))
		if len(n.Nics) > 0 {
			keys := make([]string, 0, len(n.Nics))
			for k := range n.Nics {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			parts := make([]string, 0, len(keys))
			for _, k := range keys {
				parts = append(parts, k+" "+n.Nics[k])
			}
			row += styleDim.Render("  " + truncate(strings.Join(parts, " · "), maxInt(20, w-76)))
		}
		if n.CheckState != "" {
			row += styleDim.Render(" ") + padRight(n.CheckState, 14)
			if n.Progress > 0 {
				row += fmt.Sprintf("%3.0f%%", n.Progress*100)
			}
		}
		if n.Message != "" {
			row += styleDim.Render(" " + truncate(n.Message, w-90))
		}
		b.WriteString(row + "\n")
	}

	// Current check.
	cur := currentCheck(s)
	if cur != nil {
		b.WriteString("\n" + styleBold.Render("CURRENT") + "  " + styleBold.Render(cur.Name) + "  " +
			styleDim.Render(fmt.Sprintf("elapsed %s · remaining %s · duration %s",
				fmtClock(cur.ElapsedSeconds), fmtClock(cur.RemainingSeconds), fmtClock(cur.DurationSeconds))) + "\n")
		if len(cur.Pairs) > 0 {
			b.WriteString(renderPairCheck(*cur, w))
		} else {
			if cur.Method != "" {
				b.WriteString(styleDim.Render("  $ "+truncate(cur.Method, w-8)) + "\n")
			}
			if ev := evidenceShort(*cur); ev != "" {
				b.WriteString("  " + truncate(ev, w-4) + "\n")
			}
		}
		if cur.Error != "" {
			b.WriteString(styleRed.Render("  error: "+truncate(cur.Error, w-10)) + "\n")
		}
	}

	// Pairwise checks always show the last two log lines (the full log tail
	// is still available with `l`).
	if !m.showLogs && cur != nil && len(cur.Pairs) > 0 && len(s.Logs) > 0 {
		logs := s.Logs
		if len(logs) > 2 {
			logs = logs[len(logs)-2:]
		}
		b.WriteString("\n" + styleBold.Render("LOGS") + styleDim.Render(" (last "+fmt.Sprint(len(logs))+" lines)") + "\n")
		for _, l := range logs {
			ts := l.Time
			if len(ts) >= 19 {
				ts = ts[11:19]
			}
			lineStyle := styleDim
			switch strings.ToUpper(l.Level) {
			case "ERROR":
				lineStyle = styleRed
			case "WARN":
				lineStyle = styleYellow
			}
			b.WriteString(styleDim.Render("  "+ts+" ") + lineStyle.Render(padRight(strings.ToUpper(l.Level), 5)) + " " +
				styleDim.Render(truncate(l.Message, w-16)) + "\n")
		}
	}

	// Help.
	if m.showHelp {
		b.WriteString("\n" + stylePurple.Bold(true).Render("KEYS") + "\n" +
			styleDim.Render("  q / ctrl+c  cancel the run (asks for confirmation)\n  l           toggle the log tail\n  ?           toggle this help\n  esc         close help") + "\n")
	}

	// Logs.
	if m.showLogs {
		maxLines := m.h - 20
		if maxLines < 3 {
			maxLines = 3
		}
		logs := s.Logs
		if len(logs) > maxLines {
			logs = logs[len(logs)-maxLines:]
		}
		b.WriteString("\n" + styleBold.Render("LOGS") + styleDim.Render(" (last "+fmt.Sprint(len(logs))+" lines)") + "\n")
		for _, l := range logs {
			ts := ""
			if len(l.Time) >= 19 {
				ts = l.Time[11:19] + " "
			} else if l.Time != "" {
				ts = l.Time + " "
			}
			lineStyle := styleDim
			switch strings.ToUpper(l.Level) {
			case "ERROR":
				lineStyle = styleRed
			case "WARN":
				lineStyle = styleYellow
			}
			b.WriteString(styleDim.Render("  "+ts) + lineStyle.Render(padRight(strings.ToUpper(l.Level), 5)) + " " +
				styleDim.Render(truncate(l.Message, w-16)) + "\n")
		}
	}

	// Footer.
	b.WriteString("\n")
	if m.confirm {
		b.WriteString(styleRed.Bold(true).Render("Cancel the run? Cleanup of stress processes will be attempted. [y/N]"))
	} else {
		b.WriteString(styleDim.Render("q cancel · l logs · ? help"))
	}
	return b.String()
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func pairKey(p state.PairInfo) string {
	if p.State == "running" {
		return "RUNNING"
	}
	if p.State == "pending" || p.State == "" {
		return "PENDING"
	}
	return strings.ToUpper(p.Verdict)
}

func pairRank(k string) int {
	switch k {
	case "ERROR":
		return 0
	case "FAIL":
		return 1
	case "WARN":
		return 2
	case "SKIP":
		return 3
	case "PASS":
		return 4
	case "RUNNING":
		return 5
	default:
		return 6
	}
}

func pairStyle(k string) lipgloss.Style {
	switch k {
	case "PASS":
		return styleGreen
	case "FAIL", "ERROR":
		return styleRed
	case "SKIP", "WARN":
		return styleYellow
	case "RUNNING":
		return styleCyan
	default:
		return styleDim
	}
}

// pairSummary renders the compact PASS/FAIL/SKIP/ERROR/status counts.
func pairSummary(c state.CheckInfo) string {
	counts := map[string]int{}
	for _, p := range c.Pairs {
		counts[pairKey(p)]++
	}
	parts := make([]string, 0, 4)
	for _, k := range []string{"PASS", "FAIL", "SKIP", "ERROR"} {
		if counts[k] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[k], k))
		}
	}
	done := counts["PASS"] + counts["FAIL"] + counts["SKIP"] + counts["ERROR"]
	text := strings.Join(parts, " · ")
	if c.State == state.CheckRunning {
		if text == "" {
			text = fmt.Sprintf("%d/%d done", done, len(c.Pairs))
		} else {
			text += fmt.Sprintf(" · %d/%d done", done, len(c.Pairs))
		}
	}
	if text == "" {
		text = fmt.Sprintf("%d/%d done", done, len(c.Pairs))
	}
	return text
}

func fmtRateTUI(mbps float64) string {
	if mbps <= 0 {
		return "—"
	}
	if mbps >= 1000 {
		g := mbps / 1000
		if g == float64(int(g)) {
			return fmt.Sprintf("%.0f Gbps", g)
		}
		return strings.TrimRight(fmt.Sprintf("%.2f", g), "0") + " Gbps"
	}
	return fmt.Sprintf("%.0f Mbps", mbps)
}

// renderPairCheck renders the pairwise plan/results table for the current
// check: failures/low bandwidth first, current running row highlighted.
func renderPairCheck(c state.CheckInfo, w int) string {
	var b strings.Builder
	// Title and status summary.
	status := "RUNNING"
	statusStyle := styleCyan
	if c.State == state.CheckDone {
		status = c.Verdict
		if status == "" {
			status = "DONE"
		}
		statusStyle = colorForVerdict(status)
	}
	thr := c.ThresholdPercent
	if thr <= 0 {
		thr = 90
	}
	fmt.Fprintf(&b, "  %s  %s  threshold ≥ %.0f%%  ·  ethtool Speed baseline\n",
		statusStyle.Bold(true).Render(status), styleDim.Render(fmt.Sprintf("%s  %d NICs (%s) · %d pairs · %d directions",
			fmtClock(c.DurationSeconds), len(c.NICs), strings.Join(c.NICs, ", "), len(c.Pairs)/2, len(c.Pairs))), thr)
	if c.State == state.CheckRunning && c.Message != "" {
		b.WriteString("  " + styleCyan.Render(truncate(c.Message, w-4)) + "\n")
	}
	if c.Method != "" && c.State != state.CheckRunning {
		b.WriteString(styleDim.Render("  $ "+truncate(c.Method, w-8)) + "\n")
	}

	// Sort failures first, then SKIP/PASS, running, pending; stable by index.
	pairs := append([]state.PairInfo(nil), c.Pairs...)
	sort.SliceStable(pairs, func(i, j int) bool {
		ri, rj := pairRank(pairKey(pairs[i])), pairRank(pairKey(pairs[j]))
		if ri != rj {
			return ri < rj
		}
		return pairs[i].Index < pairs[j].Index
	})
	b.WriteString("  " + styleBold.Render("IPERF2 RESULTS") +
		styleDim.Render(fmt.Sprintf("  threshold ≥ %.0f%%  ·  completed %d/%d  ·  sorted: failures first",
			thr, countPairDone(c.Pairs), len(c.Pairs))) + "\n")
	header := fmt.Sprintf("  %-5s %-21s %-8s %-12s %-10s %-7s %-8s %s",
		"NIC", "TRAFFIC", "DIR", "SUM", "BASELINE", "UTIL", "VERDICT", "NOTE")
	b.WriteString(styleBold.Render(header) + "\n")
	for _, p := range pairs {
		k := pairKey(p)
		dir := "forward"
		if p.Reverse {
			dir = "reverse"
		}
		sum := "—"
		base := "—"
		util := "—"
		if p.State == "running" {
			sum = "measuring…"
		}
		if p.State == "done" && p.SumMbps > 0 {
			sum = fmtRateTUI(p.SumMbps)
		}
		if p.BaselineMbps > 0 {
			base = fmtRateTUI(p.BaselineMbps)
		}
		if p.State == "done" && p.UtilizationPercent > 0 {
			util = fmt.Sprintf("%.1f%%", p.UtilizationPercent)
		}
		note := p.Note
		if note == "" {
			switch k {
			case "PASS":
				note = "within target"
			case "RUNNING":
				note = "live"
			case "PENDING":
				note = "waiting"
			}
		}
		nic := padRight(truncate(p.NIC, 5), 5)
		traffic := padRight(truncate(p.From+" -> "+p.To, 21), 21)
		dirCol := padRight(dir, 8)
		sumCol := padRight(sum, 12)
		baseCol := padRight(base, 10)
		utilCol := padRight(util, 7)
		verdictCol := padRight(k, 8)
		noteW := w - 85
		if noteW < 12 {
			noteW = 12
		}
		noteCol := truncate(note, noteW)
		if k == "RUNNING" {
			b.WriteString(styleCyan.Render(fmt.Sprintf("  %s %s %s %s %s %s %s %s",
				nic, traffic, dirCol, sumCol, baseCol, utilCol, verdictCol, noteCol)) + "\n")
		} else {
			b.WriteString(fmt.Sprintf("  %s %s %s %s %s %s %s %s\n",
				nic, traffic, dirCol, sumCol, baseCol, utilCol,
				pairStyle(k).Render(verdictCol), pairStyle(k).Render(noteCol)))
		}
	}
	return b.String()
}

func countPairDone(pairs []state.PairInfo) int {
	n := 0
	for _, p := range pairs {
		if p.State == "done" {
			n++
		}
	}
	return n
}

func colorForRunState(s string) lipgloss.Style {
	switch s {
	case state.CheckRunning:
		return styleCyan
	case state.CheckDone:
		return styleGreen
	default:
		return styleDim
	}
}

func padRight(s string, w int) string {
	if len([]rune(s)) >= w {
		return s
	}
	return s + strings.Repeat(" ", w-len([]rune(s)))
}

func fmtClock(sec float64) string {
	if sec < 0 {
		sec = 0
	}
	n := int(sec + 0.5)
	h := n / 3600
	m := (n % 3600) / 60
	ss := n % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, ss)
	}
	return fmt.Sprintf("%02d:%02d", m, ss)
}

func currentCheck(s state.Snapshot) *state.CheckInfo {
	for i := range s.Checks {
		if s.Checks[i].State == state.CheckRunning {
			return &s.Checks[i]
		}
	}
	for i := len(s.Checks) - 1; i >= 0; i-- {
		if s.Checks[i].State == state.CheckDone {
			return &s.Checks[i]
		}
	}
	return nil
}

// evidenceShort renders the most important metric values of a check.
func evidenceShort(c state.CheckInfo) string {
	parts := make([]string, 0, 3)
	for _, m := range c.Metrics {
		k := m.Key
		if k == "exit_code" || k == "run_seconds" || k == "stressor_exit_code" || k == "stressor_started" {
			continue
		}
		v := m.Display
		if v == "" {
			v = fmt.Sprintf("%g", m.Value)
		}
		parts = append(parts, k+"="+v)
		if len(parts) >= 3 {
			break
		}
	}
	if len(parts) == 0 && len(c.Findings) > 0 {
		f := c.Findings[0]
		parts = append(parts, fmt.Sprintf("%s=%g (%s)", f.Metric, f.Actual, f.Expected))
	}
	return strings.Join(parts, "  ")
}
