// Package tui renders the live terminal console (bubbletea + lipgloss).
//
// The TUI is a pure view over state.Store: the runner never knows it exists.
// Keys: q / Ctrl-C cancel (with confirmation), l logs, ? help.
package tui

import (
	"context"
	"fmt"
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
			if ev := evidenceShort(c); ev != "" {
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
			if ev := evidenceShort(c); ev != "" {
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
		if cur.Method != "" {
			b.WriteString(styleDim.Render("  $ "+truncate(cur.Method, w-8)) + "\n")
		}
		if ev := evidenceShort(*cur); ev != "" {
			b.WriteString("  " + truncate(ev, w-4) + "\n")
		}
		if cur.Error != "" {
			b.WriteString(styleRed.Render("  error: "+truncate(cur.Error, w-10)) + "\n")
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
