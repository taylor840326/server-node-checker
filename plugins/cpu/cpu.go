// Package cpu implements the CPU saturation stress check using stress-ng.
package cpu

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

// Descriptor is the static metadata of the cpu plugin.
var Descriptor = plugin.Descriptor{
	Name:        "cpu",
	Category:    "cpu",
	Version:     "1.0.0",
	Description: "CPU saturation stress check using stress-ng",
	Checks:      []string{"cpu"},
	Requirements: []plugin.Requirement{{
		Name: "stress-ng", MinVersion: "0.18.0",
		Platforms: []string{"linux/amd64", "linux/arm64"},
		Apt:       "stress-ng", Dnf: "stress-ng",
	}},
	Defaults: map[plugin.Profile]plugin.ProfileSpec{
		plugin.ProfileFast:    {DefaultDuration: "1h"},
		plugin.ProfileDurable: {DefaultDuration: "24h"},
	},
	Order: 20,
}

// Plugin is the cpu stress plugin.
type Plugin struct {
	plugin.Base
}

// New returns a new cpu plugin instance.
func New() plugin.Plugin { return &Plugin{Base: plugin.Base{Desc: Descriptor}} }

func init() { plugin.Register(New) }

// DefaultCriteria returns the plugin's built-in rules (lowest priority).
func (p *Plugin) DefaultCriteria() criteria.Criteria {
	return criteria.Criteria{
		APIVersion: "snc/v1", Kind: "Criteria",
		Spec: criteria.CriteriaSpec{Checks: map[string]criteria.CheckCriteria{
			"cpu": {Missing: criteria.MissingError, Rules: []criteria.Rule{
				{Metric: "compute_errors", Op: "==", Value: f(0), Severity: criteria.SeverityFail, Source: "plugin"},
				{Metric: "exit_code", Op: "==", Value: f(0), Severity: criteria.SeverityFail, Source: "plugin"},
				{Metric: "cpu_busy_percent", Op: ">=", Value: f(95), Severity: criteria.SeverityWarn, Source: "plugin"},
			}},
		}},
	}
}

func f(v float64) *float64 { return &v }

// Describe renders the planned stress-ng command.
func (p *Plugin) Describe(options map[string]any, duration time.Duration) string {
	workers := intOpt(options, "workers", 0)
	method := strOpt(options, "method", "all")
	return fmt.Sprintf("stress-ng --cpu %d --cpu-method %s --metrics-brief --timeout %s", workers, method, scenarioDur(duration))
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

// Collect runs stress-ng on all CPUs for env.Duration and samples /proc/stat.
func (p *Plugin) Collect(ctx context.Context, env *plugin.Env) (plugin.Data, error) {
	dur := env.Duration
	if dur <= 0 {
		dur = time.Hour
	}
	workers := intOpt(env.Options, "workers", 0)
	method := strOpt(env.Options, "method", "all")

	labels := map[string]string{}
	if res, err := env.Exec.Run(ctx, []string{"sh", "-c",
		"grep -m1 'model name' /proc/cpuinfo | cut -d: -f2- | sed 's/^ //'; nproc 2>/dev/null || grep -c ^processor /proc/cpuinfo; stress-ng --version 2>/dev/null | head -1"},
		node.RunOptions{}); err == nil {
		ls := splitLines(res.Stdout)
		if len(ls) > 0 {
			labels["cpu_model"] = ls[0]
		}
		if len(ls) > 1 {
			labels["cpu_cores"] = ls[1]
		}
		if len(ls) > 2 {
			labels["stress_ng_version"] = ls[2]
		}
	}

	argv := []string{"stress-ng", "--cpu", strconv.Itoa(workers), "--cpu-method", method,
		"--metrics-brief", "--timeout", fmt.Sprintf("%ds", int(dur.Seconds()+0.5))}
	labels["command"] = strings.Join(argv, " ")

	var mu sync.Mutex
	var lines []string
	onLine := func(line string) {
		mu.Lock()
		if len(lines) < 400 {
			lines = append(lines, line)
		}
		mu.Unlock()
	}

	initial, _ := readStat(ctx, env.Exec)
	prev := initial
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
				cur, ok := readStat(ctx, env.Exec)
				if !ok {
					continue
				}
				if b, ok := busyPercent(prev, cur); ok && env.Report != nil {
					env.Report("cpu_busy_percent", b)
				}
				prev = cur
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

	busy := 0.0
	if final, ok := readStat(ctx, env.Exec); ok {
		if b, ok := busyPercent(initial, final); ok {
			busy = b
		}
	}

	mu.Lock()
	outLines := append([]string(nil), lines...)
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
	load := 0.0
	if r, err := env.Exec.Run(ctx, []string{"sh", "-c", "cut -d' ' -f1 /proc/loadavg"}, node.RunOptions{}); err == nil {
		load, _ = strconv.ParseFloat(strings.TrimSpace(r.Stdout), 64)
	}

	m := map[string]float64{
		"exit_code":        float64(res.ExitCode),
		"compute_errors":   float64(errCount),
		"cpu_busy_percent": round1(busy),
		"duration_sec":     round1(res.Duration.Seconds()),
		"load_average":     round1(load),
	}
	if v := intOpt(env.Options, "workers", 0); v > 0 {
		m["workers"] = float64(v)
	} else if cores, err := strconv.Atoi(labels["cpu_cores"]); err == nil {
		m["workers"] = float64(cores)
	}
	ev := fmt.Sprintf("cmd: %s\nexit_code: %d\ncompute_errors: %d\ncpu_busy_percent: %.1f\noutput tail:\n%s",
		labels["command"], res.ExitCode, errCount, busy, tail(strings.Join(outLines, "\n"), 20))
	return plugin.Data{Metrics: m, Labels: labels, Evidence: ev}, nil
}

type statSample struct{ busy, total float64 }

func readStat(ctx context.Context, exec node.Executor) (statSample, bool) {
	res, err := exec.Run(ctx, []string{"sh", "-c", "head -1 /proc/stat"}, node.RunOptions{})
	if err != nil || res.ExitCode != 0 {
		return statSample{}, false
	}
	fields := strings.Fields(res.Stdout)
	if len(fields) < 9 {
		return statSample{}, false
	}
	var vals []float64
	for _, fv := range fields[1:] {
		v, err := strconv.ParseFloat(fv, 64)
		if err != nil {
			continue
		}
		vals = append(vals, v)
	}
	if len(vals) < 4 {
		return statSample{}, false
	}
	var total float64
	for i := 0; i < 8 && i < len(vals); i++ {
		total += vals[i]
	}
	idle := vals[3]
	if len(vals) > 4 {
		idle += vals[4]
	}
	return statSample{busy: total - idle, total: total}, true
}

func busyPercent(prev, cur statSample) (float64, bool) {
	dt := cur.total - prev.total
	if dt <= 0 {
		return 0, false
	}
	b := (cur.busy - prev.busy) / dt * 100
	if b < 0 {
		b = 0
	}
	if b > 100 {
		b = 100
	}
	return b, true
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
