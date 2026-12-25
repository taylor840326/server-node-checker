package criteria

import (
	"strings"
	"testing"
)

func fptr(v float64) *float64 { return &v }

func parse(t *testing.T, doc string) Criteria {
	t.Helper()
	c, err := ParseYAML([]byte(doc), "test")
	if err != nil {
		t.Fatalf("ParseYAML: %v", err)
	}
	return c
}

func TestParseYAMLValid(t *testing.T) {
	c := parse(t, `
apiVersion: snc/v1
kind: Criteria
metadata: { name: default }
spec:
  checks:
    cpu:
      missing: error
      rules:
        - metric: compute_errors
          op: "=="
          value: 0
          severity: fail
        - metric: cpu_busy_percent
          op: ">="
          value: 95
          severity: warn
`)
	cc, ok := c.Check("cpu")
	if !ok {
		t.Fatal("cpu criteria missing")
	}
	if len(cc.Rules) != 2 {
		t.Fatalf("want 2 rules, got %d", len(cc.Rules))
	}
	// severities are normalized to upper case
	if cc.Rules[0].Severity != SeverityFail || cc.Rules[1].Severity != SeverityWarn {
		t.Fatalf("severity normalization: %q %q", cc.Rules[0].Severity, cc.Rules[1].Severity)
	}
}

func TestParseYAMLInvalid(t *testing.T) {
	cases := map[string]string{
		"unknown field": `
apiVersion: snc/v1
kind: Criteria
spec:
  checks:
    cpu:
      rules:
        - metric: x
          op: ">="
          value: 1
          bogus: true
`,
		"bad op": `
apiVersion: snc/v1
kind: Criteria
spec:
  checks:
    cpu:
      rules:
        - metric: x
          op: "=~"
          value: 1
`,
		"missing value": `
apiVersion: snc/v1
kind: Criteria
spec:
  checks:
    cpu:
      rules:
        - metric: x
          op: ">="
`,
		"bad severity": `
apiVersion: snc/v1
kind: Criteria
spec:
  checks:
    cpu:
      rules:
        - metric: x
          op: ">="
          value: 1
          severity: critical
`,
		"bad missing": `
apiVersion: snc/v1
kind: Criteria
spec:
  checks:
    cpu:
      missing: explode
`,
		"between reversed": `
apiVersion: snc/v1
kind: Criteria
spec:
  checks:
    cpu:
      rules:
        - metric: x
          op: between
          value: 5
          value2: 1
`,
		"in without values": `
apiVersion: snc/v1
kind: Criteria
spec:
  checks:
    cpu:
      rules:
        - metric: x
          op: in
`,
	}
	for name, doc := range cases {
		if _, err := ParseYAML([]byte(doc), "test"); err == nil {
			t.Errorf("%s: expected error, got nil", name)
		}
	}
}

func TestEvaluateOperators(t *testing.T) {
	cc := CheckCriteria{Missing: MissingError, Rules: []Rule{
		{Metric: "eq", Op: "==", Value: fptr(0), Severity: SeverityFail},
		{Metric: "ne", Op: "!=", Value: fptr(1), Severity: SeverityFail},
		{Metric: "gt", Op: ">", Value: fptr(10), Severity: SeverityFail},
		{Metric: "ge", Op: ">=", Value: fptr(95), Severity: SeverityWarn},
		{Metric: "lt", Op: "<", Value: fptr(5), Severity: SeverityFail},
		{Metric: "le", Op: "<=", Value: fptr(5), Severity: SeverityFail},
		{Metric: "in", Op: "in", Values: []float64{1, 2}, Severity: SeverityFail},
		{Metric: "nin", Op: "not_in", Values: []float64{3, 4}, Severity: SeverityFail},
		{Metric: "bet", Op: "between", Value: fptr(1), Value2: fptr(3), Severity: SeverityFail},
	}}
	metrics := map[string]float64{
		"eq": 0, "ne": 2, "gt": 11, "ge": 95, "lt": 4, "le": 5,
		"in": 2, "nin": 7, "bet": 2,
	}
	evals := Evaluate(metrics, cc, "test")
	if len(evals) != len(cc.Rules) {
		t.Fatalf("want %d evals, got %d", len(cc.Rules), len(evals))
	}
	for _, e := range evals {
		if !e.Matched {
			t.Errorf("metric %s: expected match (%s)", e.Metric, e.Message)
		}
		if !e.HasActual {
			t.Errorf("metric %s: HasActual=false", e.Metric)
		}
	}
	// One failing boundary
	metrics["ge"] = 94.9
	metrics["bet"] = 3.1
	evals = Evaluate(metrics, cc, "test")
	for _, e := range evals {
		if e.Metric == "ge" || e.Metric == "bet" {
			if e.Matched {
				t.Errorf("metric %s: expected no match", e.Metric)
			}
		}
	}
}

func TestEvaluateMissingMetrics(t *testing.T) {
	rule := Rule{Metric: "m", Op: "==", Value: fptr(0), Severity: SeverityFail}
	metrics := map[string]float64{}

	evals := Evaluate(metrics, CheckCriteria{Missing: MissingError, Rules: []Rule{rule}}, "test")
	if len(evals) != 1 || evals[0].Severity != "ERROR" || evals[0].Matched || evals[0].HasActual {
		t.Fatalf("missing=error: %+v", evals)
	}

	evals = Evaluate(metrics, CheckCriteria{Missing: MissingWarn, Rules: []Rule{rule}}, "test")
	if len(evals) != 1 || evals[0].Severity != SeverityWarn {
		t.Fatalf("missing=warn: %+v", evals)
	}

	evals = Evaluate(metrics, CheckCriteria{Missing: MissingIgnore, Rules: []Rule{rule}}, "test")
	if len(evals) != 0 {
		t.Fatalf("missing=ignore: want 0 evals, got %+v", evals)
	}

	// Default missing policy is error.
	evals = Evaluate(metrics, CheckCriteria{Rules: []Rule{rule}}, "test")
	if len(evals) != 1 || evals[0].Severity != "ERROR" {
		t.Fatalf("default missing policy: %+v", evals)
	}
}

func TestMergeOverride(t *testing.T) {
	base := parse(t, `
apiVersion: snc/v1
kind: Criteria
spec:
  checks:
    cpu:
      missing: error
      rules:
        - metric: compute_errors
          op: "=="
          value: 0
          severity: fail
        - metric: cpu_busy_percent
          op: ">="
          value: 95
          severity: warn
`)
	override := parse(t, `
apiVersion: snc/v1
kind: Criteria
spec:
  checks:
    cpu:
      rules:
        - metric: cpu_busy_percent
          op: ">="
          value: 90
          severity: fail
        - metric: extra
          op: "=="
          value: 1
          severity: info
    memory:
      rules:
        - metric: oom_events
          op: "=="
          value: 0
`)
	merged := Merge(base, override, "user:test.yaml")
	cc, _ := merged.Check("cpu")
	if cc.Missing != MissingError {
		t.Fatalf("missing policy lost: %q", cc.Missing)
	}
	if len(cc.Rules) != 3 {
		t.Fatalf("want 3 cpu rules (2 base + 1 appended), got %d", len(cc.Rules))
	}
	if cc.Rules[0].Metric != "compute_errors" {
		t.Fatalf("base order not kept: %+v", cc.Rules)
	}
	busy := cc.Rules[1]
	if busy.Value == nil || *busy.Value != 90 || busy.Severity != SeverityFail {
		t.Fatalf("override not applied: %+v", busy)
	}
	if busy.Source != "user:test.yaml" {
		t.Fatalf("source = %q", busy.Source)
	}
	if cc.Rules[2].Metric != "extra" || cc.Rules[2].Source != "user:test.yaml" {
		t.Fatalf("appended rule: %+v", cc.Rules[2])
	}
	mc, ok := merged.Check("memory")
	if !ok || len(mc.Rules) != 1 || mc.Rules[0].Severity != SeverityFail || mc.Rules[0].Source != "user:test.yaml" {
		t.Fatalf("memory criteria: %+v", mc)
	}
	// Base must not be mutated by Merge.
	b, _ := base.Check("cpu")
	if *b.Rules[1].Value != 95 {
		t.Fatalf("Merge mutated base: %+v", b.Rules[1])
	}
}

func TestExpectedFormat(t *testing.T) {
	cases := []struct {
		r    Rule
		want string
	}{
		{Rule{Metric: "m", Op: "==", Value: fptr(0)}, "== 0"},
		{Rule{Metric: "m", Op: ">=", Value: fptr(95.5)}, ">= 95.5"},
		{Rule{Metric: "m", Op: "in", Values: []float64{1, 2}}, "in [1, 2]"},
		{Rule{Metric: "m", Op: "between", Value: fptr(1), Value2: fptr(2)}, "between 1 and 2"},
		{Rule{Metric: "m", Op: "not_in", Values: []float64{3}}, "not_in [3]"},
	}
	for _, c := range cases {
		if got := c.r.Expected(); got != c.want {
			t.Errorf("Expected(%+v) = %q, want %q", c.r, got, c.want)
		}
	}
}

func TestEvaluateMessageFormat(t *testing.T) {
	cc := CheckCriteria{Rules: []Rule{{Metric: "compute_errors", Op: "==", Value: fptr(0), Severity: SeverityFail}}}
	evals := Evaluate(map[string]float64{"compute_errors": 0.5}, cc, "plugin")
	if len(evals) != 1 {
		t.Fatalf("want 1 eval, got %d", len(evals))
	}
	if !strings.Contains(evals[0].Message, "compute_errors = 0.5") {
		t.Errorf("message = %q", evals[0].Message)
	}
	if evals[0].Matched {
		t.Errorf("0.5 == 0 should not match")
	}
}
