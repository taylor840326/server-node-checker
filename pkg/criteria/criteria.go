// Package criteria implements the declarative rule language used to judge
// check metrics (see docs/architecture/architecture.md §4.4).
package criteria

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Severities that rules may produce (strings mirror plugin.Verdict values).
const (
	SeverityWarn = "WARN"
	SeverityFail = "FAIL"
	SeverityInfo = "INFO"
)

// Missing policies for metrics that a rule references but the plugin did not report.
const (
	MissingError  = "error"
	MissingWarn   = "warn"
	MissingIgnore = "ignore"
)

// Rule is one criteria rule: <metric> <op> <value> => <severity>.
type Rule struct {
	Metric   string    `yaml:"metric" json:"metric"`
	Op       string    `yaml:"op" json:"op"`
	Value    *float64  `yaml:"value,omitempty" json:"value,omitempty"`
	Value2   *float64  `yaml:"value2,omitempty" json:"value2,omitempty"`
	Values   []float64 `yaml:"values,omitempty" json:"values,omitempty"`
	Severity string    `yaml:"severity,omitempty" json:"severity,omitempty"`
	// from records the merge layer that supplied this rule (not serialized).
	Source string `yaml:"-" json:"-"`
}

// CheckCriteria is the rule set for one check id.
type CheckCriteria struct {
	Missing string `yaml:"missing,omitempty" json:"missing,omitempty"`
	Rules   []Rule `yaml:"rules,omitempty" json:"rules,omitempty"`
}

// Criteria is a full criteria document (apiVersion snc/v1, kind Criteria).
type Criteria struct {
	APIVersion string            `yaml:"apiVersion,omitempty" json:"apiVersion,omitempty"`
	Kind       string            `yaml:"kind,omitempty" json:"kind,omitempty"`
	Metadata   map[string]string `yaml:"metadata,omitempty" json:"metadata,omitempty"`
	Spec       CriteriaSpec      `yaml:"spec" json:"spec"`
	Source     string            `yaml:"-" json:"-"`
}

// CriteriaSpec holds the checks map.
type CriteriaSpec struct {
	Checks map[string]CheckCriteria `yaml:"checks" json:"checks"`
}

// Check returns the rule set for check id; ok=false if no rules are defined.
func (c Criteria) Check(id string) (CheckCriteria, bool) {
	cc, ok := c.Spec.Checks[id]
	return cc, ok
}

// ParseYAML parses and validates a criteria document.
func ParseYAML(data []byte, source string) (Criteria, error) {
	var c Criteria
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("criteria %s: %w", source, err)
	}
	c.Source = source
	if err := c.Validate(); err != nil {
		return c, fmt.Errorf("criteria %s: %w", source, err)
	}
	return c, nil
}

// Validate checks the document structure and every rule.
func (c *Criteria) Validate() error {
	for check, cc := range c.Spec.Checks {
		switch cc.Missing {
		case "", MissingError, MissingWarn, MissingIgnore:
		default:
			return fmt.Errorf("check %s: unknown missing policy %q (want error|warn|ignore)", check, cc.Missing)
		}
		for i := range cc.Rules {
			r := &cc.Rules[i]
			r.Severity = strings.ToUpper(strings.TrimSpace(r.Severity))
			if r.Severity == "" {
				r.Severity = SeverityFail
			}
			if err := r.Validate(); err != nil {
				return fmt.Errorf("check %s: rule %d: %w", check, i, err)
			}
		}
		c.Spec.Checks[check] = cc
	}
	return nil
}

// Validate checks that one rule is well-formed.
func (r *Rule) Validate() error {
	if r.Metric == "" {
		return fmt.Errorf("metric is required")
	}
	r.Severity = strings.ToUpper(strings.TrimSpace(r.Severity))
	switch r.Op {
	case "==", "!=", ">", ">=", "<", "<=":
		if r.Value == nil {
			return fmt.Errorf("op %q requires value", r.Op)
		}
	case "in", "not_in":
		if len(r.Values) == 0 {
			return fmt.Errorf("op %q requires values", r.Op)
		}
	case "between":
		if r.Value == nil || r.Value2 == nil {
			return fmt.Errorf("op \"between\" requires value and value2")
		}
		if *r.Value > *r.Value2 {
			return fmt.Errorf("op \"between\" requires value <= value2")
		}
	default:
		return fmt.Errorf("unknown op %q", r.Op)
	}
	switch r.Severity {
	case SeverityFail, SeverityWarn, SeverityInfo:
	default:
		return fmt.Errorf("unknown severity %q", r.Severity)
	}
	return nil
}

// Expected renders the right-hand side of a rule in a report-friendly way.
func (r *Rule) Expected() string {
	switch r.Op {
	case "==", "!=", ">", ">=", "<", "<=":
		return r.Op + " " + formatNum(*r.Value)
	case "in", "not_in":
		parts := make([]string, len(r.Values))
		for i, v := range r.Values {
			parts[i] = formatNum(v)
		}
		return r.Op + " [" + strings.Join(parts, ", ") + "]"
	case "between":
		return "between " + formatNum(*r.Value) + " and " + formatNum(*r.Value2)
	}
	return r.Op
}

func formatNum(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// Evaluation is the outcome of evaluating one rule against one metric value.
type Evaluation struct {
	Metric    string  `json:"metric"`
	Actual    float64 `json:"actual"`
	HasActual bool    `json:"hasActual,omitempty"`
	Op        string  `json:"op"`
	Expected  string  `json:"expected"`
	Matched   bool    `json:"matched"`
	Severity  string  `json:"severity"`
	Source    string  `json:"source,omitempty"`
	Message   string  `json:"message"`
}

// Evaluate applies a check's rules to the collected metrics. It returns one
// Evaluation per rule, plus any findings caused by missing metrics (which are
// represented as unmatched evaluations with Severity ERROR when missing=error).
// The verdict strings for missing-metric outcomes are "ERROR".
func Evaluate(metrics map[string]float64, cc CheckCriteria, source string) []Evaluation {
	missing := cc.Missing
	if missing == "" {
		missing = MissingError
	}
	out := make([]Evaluation, 0, len(cc.Rules))
	for i := range cc.Rules {
		r := cc.Rules[i]
		actual, ok := metrics[r.Metric]
		src := r.Source
		if src == "" {
			src = source
		}
		if !ok || math.IsNaN(actual) {
			switch missing {
			case MissingIgnore:
				continue
			case MissingWarn:
				out = append(out, Evaluation{Metric: r.Metric, Op: r.Op, Expected: r.Expected(), Matched: false,
					Severity: SeverityWarn, Source: src, Message: "metric not reported"})
			default:
				out = append(out, Evaluation{Metric: r.Metric, Op: r.Op, Expected: r.Expected(), Matched: false,
					Severity: "ERROR", Source: src, Message: "metric not reported"})
			}
			continue
		}
		matched := matches(r, actual)
		sev := r.Severity
		if sev == "" {
			sev = SeverityFail
		}
		msg := fmt.Sprintf("%s = %s (expected %s)", r.Metric, trimNum(actual), r.Expected())
		out = append(out, Evaluation{Metric: r.Metric, Actual: actual, HasActual: true, Op: r.Op, Expected: r.Expected(),
			Matched: matched, Severity: sev, Source: src, Message: msg})
	}
	return out
}

func trimNum(v float64) string {
	return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64)
}

func matches(r Rule, actual float64) bool {
	switch r.Op {
	case "==":
		return actual == *r.Value
	case "!=":
		return actual != *r.Value
	case ">":
		return actual > *r.Value
	case ">=":
		return actual >= *r.Value
	case "<":
		return actual < *r.Value
	case "<=":
		return actual <= *r.Value
	case "between":
		return actual >= *r.Value && actual <= *r.Value2
	case "in":
		for _, v := range r.Values {
			if actual == v {
				return true
			}
		}
		return false
	case "not_in":
		for _, v := range r.Values {
			if actual == v {
				return false
			}
		}
		return true
	}
	return false
}

// Merge builds a new Criteria where override rules replace base rules with the
// same metric (later layer wins), keeping base rule order and appending new
// metrics. Missing policy from override is used when set.
func Merge(base, override Criteria, overrideSource string) Criteria {
	out := Criteria{APIVersion: "snc/v1", Kind: "Criteria", Spec: CriteriaSpec{Checks: map[string]CheckCriteria{}}}
	for id, cc := range base.Spec.Checks {
		rc := cc
		rc.Rules = append([]Rule(nil), cc.Rules...)
		out.Spec.Checks[id] = rc
	}
	for id, oc := range override.Spec.Checks {
		cur, ok := out.Spec.Checks[id]
		if !ok {
			cur = CheckCriteria{}
		}
		if oc.Missing != "" {
			cur.Missing = oc.Missing
		}
		for _, r := range oc.Rules {
			if r.Severity == "" {
				r.Severity = SeverityFail
			}
			if r.Source == "" {
				r.Source = overrideSource
			}
			replaced := false
			for i := range cur.Rules {
				if cur.Rules[i].Metric == r.Metric {
					cur.Rules[i] = r
					replaced = true
					break
				}
			}
			if !replaced {
				cur.Rules = append(cur.Rules, r)
			}
		}
		out.Spec.Checks[id] = cur
	}
	return out
}
