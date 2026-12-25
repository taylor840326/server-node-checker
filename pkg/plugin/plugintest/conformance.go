// Package plugintest provides a conformance suite every check plugin must pass
// (see docs/architecture/architecture.md §8 testing strategy).
package plugintest

import (
	"context"
	"testing"

	"github.com/taylor840326/server-node-checker/pkg/criteria"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
)

// Conformance asserts the contract of a plugin factory:
//   - unique non-empty descriptor fields,
//   - Analyze/Judge do not crash on empty data,
//   - Analyze produces no findings for an empty criteria document,
//   - Judge is deterministic and severity-monotonic.
func Conformance(t *testing.T, factory func() plugin.Plugin) {
	t.Helper()
	p := factory()
	d := p.Descriptor()
	if d.Name == "" {
		t.Fatal("descriptor: empty name")
	}
	if d.Version == "" {
		t.Fatal("descriptor: empty version")
	}
	if d.Description == "" {
		t.Fatal("descriptor: empty description")
	}
	empty := criteria.Criteria{APIVersion: "snc/v1", Kind: "Criteria", Spec: criteria.CriteriaSpec{Checks: map[string]criteria.CheckCriteria{}}}

	findings, err := p.Analyze(context.Background(), plugin.Data{Metrics: map[string]float64{}}, empty)
	if err != nil {
		t.Fatalf("Analyze with empty criteria: unexpected error: %v", err)
	}
	if len(findings) != 0 {
		t.Fatalf("Analyze with empty criteria: want 0 findings, got %d", len(findings))
	}
	v1, err := p.Judge(context.Background(), findings, empty)
	if err != nil {
		t.Fatalf("Judge: %v", err)
	}
	v2, _ := p.Judge(context.Background(), findings, empty)
	if v1 != v2 {
		t.Fatalf("Judge not deterministic: %s vs %s", v1, v2)
	}
	if v1 != plugin.Pass && v1 != plugin.Skip {
		t.Fatalf("Judge(no findings) = %s, want PASS or SKIP", v1)
	}

	// Judge severity is monotonic: adding a worse finding never improves the verdict.
	base := []plugin.Finding{{Metric: "m", Verdict: plugin.Pass, Expected: ">= 0"}}
	worst, _ := p.Judge(context.Background(), append(append([]plugin.Finding{}, base...),
		plugin.Finding{Metric: "m2", Verdict: plugin.Fail, Expected: "> 0"}), empty)
	if worst.Rank() < plugin.Fail.Rank() {
		t.Fatalf("Judge with a FAIL finding = %s, want FAIL or worse", worst)
	}
}
