// Package plugin defines the check plugin contract, the compiled-in registry
// and shared helpers (see docs/architecture/architecture.md §4).
package plugin

import (
	"context"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/criteria"
	"github.com/taylor840326/server-node-checker/pkg/node"
)

// Profile is a duration/parameter tier ("fast" or "durable" today).
type Profile string

const (
	ProfileFast    Profile = "fast"
	ProfileDurable Profile = "durable"
)

// Verdict is the outcome of one check on one node or overall.
type Verdict string

const (
	Pass  Verdict = "PASS"
	Warn  Verdict = "WARN"
	Fail  Verdict = "FAIL"
	Error Verdict = "ERROR"
	Skip  Verdict = "SKIP"
)

// Rank orders verdicts by severity (higher = worse).
func (v Verdict) Rank() int {
	switch v {
	case Pass:
		return 1
	case Warn:
		return 2
	case Fail:
		return 3
	case Error:
		return 4
	}
	return 0
}

// Worst returns the most severe verdict in vs (empty slice => SKIP).
func Worst(vs ...Verdict) Verdict {
	worst := Skip
	for _, v := range vs {
		if v.Rank() > worst.Rank() {
			worst = v
		}
	}
	return worst
}

// Requirement declares an external tool a plugin needs on every target node.
type Requirement struct {
	Name       string   `json:"name" yaml:"name"`
	MinVersion string   `json:"minVersion" yaml:"minVersion"`
	Platforms  []string `json:"platforms,omitempty" yaml:"platforms,omitempty"`
	Apt        string   `json:"apt,omitempty" yaml:"apt,omitempty"`
	Dnf        string   `json:"dnf,omitempty" yaml:"dnf,omitempty"`
}

// ProfileSpec is a plugin's default for a profile.
type ProfileSpec struct {
	DefaultDuration string `json:"defaultDuration,omitempty" yaml:"defaultDuration,omitempty"`
}

// Descriptor is the static metadata of a plugin.
type Descriptor struct {
	Name         string                  `json:"name"`
	Category     string                  `json:"category,omitempty"`
	Version      string                  `json:"version"`
	Description  string                  `json:"description"`
	Checks       []string                `json:"checks"`
	Requirements []Requirement           `json:"requirements,omitempty"`
	Defaults     map[Profile]ProfileSpec `json:"-"`
	Order        int                     `json:"-"`
	// Pairwise marks checks orchestrated centrally by the runner (for
	// example iperf2) rather than collected independently per node.
	Pairwise bool `json:"pairwise,omitempty"`
}

// Env is what the framework hands to a plugin for one node and one check.
type Env struct {
	Node     node.Node
	Exec     node.Executor
	Profile  Profile
	Duration time.Duration
	Options  map[string]any
	// Report may be called from Collect to publish a live metric value.
	Report func(metric string, value float64)
	// Logf writes a line to the run log.
	Logf func(format string, args ...any)
	// BinaryPath is the local path of the running snc binary (for distribution).
	BinaryPath string
	// PluginBinary is the path of this plugin's executable on the target node
	// (for runtime-loaded plugins). It is set by the runner per node.
	PluginBinary string
	RunID        string
	IsControl    bool
	// Ready is set for pairwise server plugins; calling it signals that the
	// server is listening and the runner may start client tests.
	Ready func()
}

// Data is what a plugin's Collect returns.
type Data struct {
	Metrics  map[string]float64 `json:"metrics"`
	Labels   map[string]string  `json:"labels,omitempty"`
	Evidence string             `json:"evidence,omitempty"`
	// Pairs carries per-direction results for runner-orchestrated pairwise
	// checks such as iperf2.
	Pairs []PairResult `json:"pairs,omitempty"`
	// Findings carries plugin-computed findings. When non-empty the host uses
	// them directly instead of evaluating criteria rules, allowing plugins to
	// return detailed explanations and SKIP verdicts. The overall check
	// verdict is the worst finding verdict (all-SKIP => SKIP).
	Findings []Finding `json:"findings,omitempty"`
	// Consistency asks the runner to compare a per-node metric across all
	// nodes after collection and warn about nodes whose value differs from
	// the majority. Rules are evaluated only when their metric is reported.
	Consistency []ConsistencyRule `json:"consistency,omitempty"`
}

// ConsistencyRule declares a cross-node consistency check for one per-node
// numeric metric. The runner compares the metric values reported by all
// nodes: when every value is equal it records a PASS finding; otherwise it
// marks the inconsistent node(s) WARN. With a unique majority value, only
// the minority nodes are warned; on a tie, all nodes reporting the metric
// are warned. Fewer than two nodes reporting the metric yields SKIP.
type ConsistencyRule struct {
	Metric string `json:"metric" yaml:"metric"`
	Label  string `json:"label,omitempty" yaml:"label,omitempty"`
}

// Finding is one rule outcome reported to the user.
type Finding struct {
	Metric   string  `json:"metric"`
	Actual   float64 `json:"actual,omitempty"`
	ActualOK bool    `json:"actualOk,omitempty"`
	Expected string  `json:"expected"`
	Verdict  Verdict `json:"verdict"`
	RuleFrom string  `json:"ruleFrom,omitempty"`
	Message  string  `json:"message"`
}

// Plugin is the check plugin contract (D-05, frozen at G2).
type Plugin interface {
	Descriptor() Descriptor
	Collect(ctx context.Context, env *Env) (Data, error)
	Analyze(ctx context.Context, data Data, c criteria.Criteria) ([]Finding, error)
	Judge(ctx context.Context, findings []Finding, c criteria.Criteria) (Verdict, error)
}

// Describer is optionally implemented by plugins that can describe the
// command they are about to run (used for dry-run plans and the UI method
// column) before Collect executes.
type Describer interface {
	Describe(options map[string]any, duration time.Duration) string
}

// Base provides default Analyze (rule evaluation) and Judge (worst verdict)
// behaviour; plugins embed it and override only what they need.
type Base struct {
	Desc Descriptor
}

// Descriptor returns the embedded descriptor.
func (b *Base) Descriptor() Descriptor { return b.Desc }

// Analyze returns plugin-computed findings when present, otherwise evaluates
// the criteria rules for the plugin's check id.
func (b *Base) Analyze(_ context.Context, data Data, c criteria.Criteria) ([]Finding, error) {
	if len(data.Findings) > 0 {
		return data.Findings, nil
	}
	cc, ok := c.Check(b.Desc.Name)
	if !ok || len(cc.Rules) == 0 {
		return nil, nil
	}
	evals := criteria.Evaluate(data.Metrics, cc, "default")
	findings := make([]Finding, 0, len(evals))
	for _, e := range evals {
		v := Pass
		if !e.Matched {
			switch e.Severity {
			case criteria.SeverityWarn:
				v = Warn
			case criteria.SeverityInfo:
				v = Pass
			default:
				v = Verdict(e.Severity) // FAIL or ERROR
			}
		}
		findings = append(findings, Finding{
			Metric: e.Metric, Actual: e.Actual, ActualOK: e.HasActual,
			Expected: e.Expected, Verdict: v, RuleFrom: e.Source, Message: e.Message,
		})
	}
	return findings, nil
}

// Judge aggregates findings: ERROR > FAIL > WARN > PASS; no findings => PASS.
func (b *Base) Judge(_ context.Context, findings []Finding, _ criteria.Criteria) (Verdict, error) {
	if len(findings) == 0 {
		return Pass, nil
	}
	vs := make([]Verdict, 0, len(findings))
	for _, f := range findings {
		vs = append(vs, f.Verdict)
	}
	return Worst(vs...), nil
}
