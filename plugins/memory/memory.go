// Package memory implements the memory saturation + churn stress check using
// stress-ng (see docs/architecture/architecture.md §7.4 and D-25: the target
// is expressed against MemTotal).
package memory

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/criteria"
	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
)

// Descriptor is the static metadata of the memory plugin.
var Descriptor = plugin.Descriptor{
	Name:        "memory",
	Category:    "memory",
	Version:     "1.0.0",
	Description: "Memory saturation and data churn stress check using stress-ng",
	Checks:      []string{"memory"},
	Requirements: []plugin.Requirement{{
		Name: "stress-ng", MinVersion: "0.18.0",
		Platforms: []string{"linux/amd64", "linux/arm64"},
		Apt:       "stress-ng", Dnf: "stress-ng",
	}},
	Defaults: map[plugin.Profile]plugin.ProfileSpec{
		plugin.ProfileFast:    {DefaultDuration: "1h"},
		plugin.ProfileDurable: {DefaultDuration: "24h"},
	},
	Order: 30,
}

// Plugin is the memory stress plugin.
type Plugin struct {
	plugin.Base
}

// New returns a new memory plugin instance.
func New() plugin.Plugin { return &Plugin{Base: plugin.Base{Desc: Descriptor}} }

func init() { plugin.Register(New) }

// DefaultCriteria returns the plugin's built-in rules (lowest priority).
func (p *Plugin) DefaultCriteria() criteria.Criteria {
	return criteria.Criteria{
		APIVersion: "snc/v1", Kind: "Criteria",
		Spec: criteria.CriteriaSpec{Checks: map[string]criteria.CheckCriteria{
			"memory": {Missing: criteria.MissingError, Rules: []criteria.Rule{
				{Metric: "compute_errors", Op: "==", Value: f(0), Severity: criteria.SeverityFail, Source: "plugin"},
				{Metric: "oom_events", Op: "==", Value: f(0), Severity: criteria.SeverityFail, Source: "plugin"},
				{Metric: "exit_code", Op: "==", Value: f(0), Severity: criteria.SeverityFail, Source: "plugin"},
				{Metric: "peak_mem_percent", Op: ">=", Value: f(90), Severity: criteria.SeverityFail, Source: "plugin"},
			}},
		}},
	}
}

func f(v float64) *float64 { return &v }

// Describe renders the planned stress-ng command (per-worker bytes are
// derived from MemTotal at Collect time).
func (p *Plugin) Describe(options map[string]any, duration time.Duration) string {
	workers := intOpt(options, "workers", 16)
	target := floatOpt(options, "targetPercent", 90)
	method := strOpt(options, "method", "all")
	return fmt.Sprintf("stress-ng --vm %d --vm-bytes %g%% of MemTotal across workers --vm-keep --vm-method %s --metrics-brief --timeout %s",
		workers, target, method, scenarioDur(duration))
}

func scenarioDur(d time.Duration) string {
	if d <= 0 {
		return "1h"
	}
	if d%time.Hour == 0 {
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	return d.String()
}

var errLineRe = regexp.MustCompile(`(?i)(stress-ng:\s*(error|fail)|cannot |unable to |insufficient |killed|oom)`)

// Collect runs stress-ng --vm with a per-worker size computed from MemTotal
// so that the workers together target targetPercent% of MemTotal, while
// --vm-keep --vm-method all keeps churning the allocated memory.
func (p *Plugin) Collect(ctx context.Context, env *plugin.Env) (plugin.Data, error) {
	dur := env.Duration
	if dur <= 0 {
		dur = time.Hour
	}
	target := floatOpt(env.Options, "targetPercent", 90)
	if target <= 0 || target > 100 {
		target = 90
	}
	workers := intOpt(env.Options, "workers", 16)
	if workers < 1 {
		workers = 1
	}
	method := strOpt(env.Options, "method", "all")

	memTotalKB, ok := readMemTotal(ctx, env.Exec)
	if !ok || memTotalKB <= 0 {
		return plugin.Data{}, fmt.Errorf("cannot read MemTotal from /proc/meminfo")
	}
	perWorker := int64(float64(memTotalKB) * 1024 * target / 100 / float64(workers))
	if perWorker < 1024 {
		perWorker = 1024
	}
	labels := map[string]string{}
	if res, err := env.Exec.Run(ctx, []string{"sh", "-c", "stress-ng --version 2>/dev/null | head -1; grep -m1 'model name' /proc/cpuinfo | cut -d: -f2- | sed 's/^ //'"}, node.RunOptions{}); err == nil {
		ls := splitLines(res.Stdout)
		if len(ls) > 0 {
			labels["stress_ng_version"] = ls[0]
		}
		if len(ls) > 1 {
			labels["cpu_model"] = ls[1]
		}
	}
	argv := []string{"stress-ng", "--vm", strconv.Itoa(workers), "--vm-bytes", fmt.Sprintf("%dB", perWorker),
		"--vm-keep", "--vm-method", method, "--metrics-brief", "--timeout", fmt.Sprintf("%ds", int(dur.Seconds()+0.5))}
	labels["command"] = strings.Join(argv, " ")
	labels["mem_total_kb"] = strconv.FormatInt(memTotalKB, 10)

	var mu sync.Mutex
	var lines []string
	onLine := func(line string) {
		mu.Lock()
		if len(lines) < 400 {
			lines = append(lines, line)
		}
		mu.Unlock()
	}

	oomBefore, _ := readOOMKill(ctx, env.Exec)
	peak := 0.0
	if used, ok := readMemUsedPercent(ctx, env.Exec); ok {
		peak = used
	}
	h, err := env.Exec.Start(ctx, argv, node.RunOptions{Sudo: true}, onLine)
	if err != nil {
		return plugin.Data{}, fmt.Errorf("start stress-ng: %w", err)
	}
	stopSample := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stopSample:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				if used, ok := readMemUsedPercent(ctx, env.Exec); ok {
					mu.Lock()
					if used > peak {
						peak = used
					}
					mu.Unlock()
					if env.Report != nil {
						env.Report("memory_used_percent", used)
					}
				}
			}
		}
	}()
	res := h.Wait()
	close(stopSample)
	wg.Wait()
	if ctx.Err() != nil {
		_ = h.Stop()
		return plugin.Data{}, ctx.Err()
	}
	if used, ok := readMemUsedPercent(ctx, env.Exec); ok {
		mu.Lock()
		if used > peak {
			peak = used
		}
		mu.Unlock()
	}
	oomAfter, _ := readOOMKill(ctx, env.Exec)
	oomEvents := 0
	if oomAfter >= oomBefore {
		oomEvents = oomAfter - oomBefore
	}

	mu.Lock()
	outLines := append([]string(nil), lines...)
	peakOut := peak
	mu.Unlock()
	errCount := 0
	for _, l := range outLines {
		if errLineRe.MatchString(l) {
			errCount++
		}
	}
	if res.ExitCode != 0 && errCount == 0 {
		errCount = 1
	}
	m := map[string]float64{
		"exit_code":           float64(res.ExitCode),
		"compute_errors":      float64(errCount),
		"peak_mem_percent":    round1(peakOut),
		"memory_used_percent": round1(peakOut),
		"oom_events":          float64(oomEvents),
		"workers":             float64(workers),
		"target_percent":      target,
		"duration_sec":        round1(res.Duration.Seconds()),
	}
	ev := fmt.Sprintf("cmd: %s\nexit_code: %d\ncompute_errors: %d\npeak_mem_percent: %.1f\noom_events: %d\noutput tail:\n%s",
		labels["command"], res.ExitCode, errCount, peakOut, oomEvents, tail(strings.Join(outLines, "\n"), 20))
	return plugin.Data{Metrics: m, Labels: labels, Evidence: ev}, nil
}

func readMemTotal(ctx context.Context, exec node.Executor) (int64, bool) {
	res, err := exec.Run(ctx, []string{"sh", "-c", "grep -E '^MemTotal:' /proc/meminfo"}, node.RunOptions{})
	if err != nil || res.ExitCode != 0 {
		return 0, false
	}
	return parseKB(res.Stdout)
}

func readMemUsedPercent(ctx context.Context, exec node.Executor) (float64, bool) {
	res, err := exec.Run(ctx, []string{"sh", "-c", "grep -E '^(MemTotal|MemAvailable):' /proc/meminfo"}, node.RunOptions{})
	if err != nil || res.ExitCode != 0 {
		return 0, false
	}
	var total, avail int64
	for _, l := range strings.Split(res.Stdout, "\n") {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		v, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			total = v
		case "MemAvailable:":
			avail = v
		}
	}
	if total <= 0 {
		return 0, false
	}
	used := float64(total-avail) / float64(total) * 100
	if used < 0 {
		used = 0
	}
	if used > 100 {
		used = 100
	}
	return used, true
}

func parseKB(s string) (int64, bool) {
	f := strings.Fields(s)
	if len(f) < 2 {
		return 0, false
	}
	v, err := strconv.ParseInt(f[1], 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func readOOMKill(ctx context.Context, exec node.Executor) (int, bool) {
	res, err := exec.Run(ctx, []string{"sh", "-c", "grep -E '^oom_kill' /proc/vmstat 2>/dev/null | awk '{s+=$2} END{print s+0}'"}, node.RunOptions{})
	if err != nil || res.ExitCode != 0 {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(res.Stdout))
	if err != nil {
		return 0, false
	}
	return n, true
}

func intOpt(opts map[string]any, key string, def int) int {
	if opts == nil {
		return def
	}
	v, ok := opts[key]
	if !ok {
		return def
	}
	switch t := v.(type) {
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	case string:
		if n, err := strconv.Atoi(t); err == nil {
			return n
		}
	}
	return def
}

func floatOpt(opts map[string]any, key string, def float64) float64 {
	if opts == nil {
		return def
	}
	v, ok := opts[key]
	if !ok {
		return def
	}
	switch t := v.(type) {
	case float64:
		return t
	case int:
		return float64(t)
	case int64:
		return float64(t)
	case string:
		if n, err := strconv.ParseFloat(t, 64); err == nil {
			return n
		}
	}
	return def
}

func strOpt(opts map[string]any, key, def string) string {
	if opts == nil {
		return def
	}
	if v, ok := opts[key]; ok {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	return def
}

func splitLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

func tail(s string, n int) string {
	ls := strings.Split(s, "\n")
	if len(ls) > n {
		ls = ls[len(ls)-n:]
	}
	return strings.Join(ls, "\n")
}

func round1(v float64) float64 {
	return float64(int64(v*10+0.5)) / 10
}
