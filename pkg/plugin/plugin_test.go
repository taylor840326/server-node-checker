package plugin

import (
	"context"
	"testing"

	"github.com/taylor840326/server-node-checker/pkg/criteria"
)

func TestVerdictRankAndWorst(t *testing.T) {
	if Pass.Rank() >= Warn.Rank() || Warn.Rank() >= Fail.Rank() || Fail.Rank() >= Error.Rank() {
		t.Fatal("verdict ranks must increase PASS < WARN < FAIL < ERROR")
	}
	if Skip.Rank() != 0 {
		t.Errorf("Skip.Rank() = %d, want 0", Skip.Rank())
	}
	cases := []struct {
		in   []Verdict
		want Verdict
	}{
		{nil, Skip},
		{[]Verdict{Pass}, Pass},
		{[]Verdict{Pass, Warn}, Warn},
		{[]Verdict{Warn, Fail, Pass}, Fail},
		{[]Verdict{Fail, Error}, Error},
		{[]Verdict{Skip, Pass}, Pass},
	}
	for _, c := range cases {
		if got := Worst(c.in...); got != c.want {
			t.Errorf("Worst(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestBaseAnalyzeAndJudge(t *testing.T) {
	desc := Descriptor{
		Name: "base-test", Version: "1.0.0", Description: "base", Checks: []string{"base-test"},
		Defaults: map[Profile]ProfileSpec{ProfileFast: {DefaultDuration: "1h"}},
	}
	b := Base{Desc: desc}
	if got := b.Descriptor(); got.Name != "base-test" {
		t.Fatalf("Descriptor().Name = %q", got.Name)
	}
	zero := 0.0
	busy := 95.0
	c := criteria.Criteria{
		APIVersion: "snc/v1", Kind: "Criteria",
		Spec: criteria.CriteriaSpec{Checks: map[string]criteria.CheckCriteria{
			"base-test": {Rules: []criteria.Rule{
				{Metric: "errors", Op: "==", Value: &zero, Severity: criteria.SeverityFail},
				{Metric: "busy", Op: ">=", Value: &busy, Severity: criteria.SeverityWarn},
			}},
		}},
	}
	findings, err := b.Analyze(context.Background(), Data{Metrics: map[string]float64{"errors": 0, "busy": 50}}, c)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 2 {
		t.Fatalf("len(findings) = %d, want 2", len(findings))
	}
	if findings[0].Verdict != Pass || findings[1].Verdict != Warn {
		t.Errorf("verdicts = %s,%s; want PASS,WARN", findings[0].Verdict, findings[1].Verdict)
	}
	v, err := b.Judge(context.Background(), findings, c)
	if err != nil {
		t.Fatal(err)
	}
	if v != Warn {
		t.Errorf("Judge = %q, want WARN", v)
	}
	// No findings => PASS.
	if v, _ := b.Judge(context.Background(), nil, c); v != Pass {
		t.Errorf("Judge(no findings) = %q, want PASS", v)
	}
	// A failing metric dominates.
	failFindings, _ := b.Analyze(context.Background(), Data{Metrics: map[string]float64{"errors": 3, "busy": 99}}, c)
	if v, _ := b.Judge(context.Background(), failFindings, c); v != Fail {
		t.Errorf("Judge(fail findings) = %q, want FAIL", v)
	}
}

func TestRegistry(t *testing.T) {
	name := "registry-test-a"
	Register(func() Plugin {
		return &stubPlugin{Base: Base{Desc: Descriptor{Name: name, Version: "1.0.0", Order: 50}}}
	})
	Register(func() Plugin {
		return &stubPlugin{Base: Base{Desc: Descriptor{Name: "registry-test-b", Version: "1.0.0", Order: 5}}}
	})
	p, ok := Get(name)
	if !ok || p.Descriptor().Name != name {
		t.Fatalf("Get(%q) = %v, %v", name, p, ok)
	}
	if _, ok := Get("registry-test-missing"); ok {
		t.Error("Get(unknown) should return false")
	}
	names := Names()
	found := false
	for _, n := range names {
		if n == name {
			found = true
		}
	}
	if !found || !sortedStrings(names) {
		t.Errorf("Names() = %v, want sorted and containing %q", names, name)
	}
	list := List()
	orderOK := true
	for i := 1; i < len(list); i++ {
		if list[i-1].Order > list[i].Order {
			orderOK = false
		}
	}
	if !orderOK {
		t.Errorf("List() not ordered by Order: %v", list)
	}
	// Duplicate registration panics.
	defer func() {
		if recover() == nil {
			t.Error("duplicate Register should panic")
		}
	}()
	Register(func() Plugin { return &stubPlugin{Base: Base{Desc: Descriptor{Name: name}}} })
}

func TestRegisterEmptyNamePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("Register with empty name should panic")
		}
	}()
	Register(func() Plugin { return &stubPlugin{} })
}

func sortedStrings(s []string) bool {
	for i := 1; i < len(s); i++ {
		if s[i-1] > s[i] {
			return false
		}
	}
	return true
}

type stubPlugin struct {
	Base
}

func (s *stubPlugin) Collect(context.Context, *Env) (Data, error) { return Data{}, nil }
