package plugin

import (
	"strings"
	"testing"
	"time"
)

func pairTestNodes() []PairNode {
	return []PairNode{
		{Name: "ctl", Address: "10.0.0.1", IsControl: true, Nics: map[string]string{"eth0": "10.0.0.1", "eth1": "10.1.0.1"}},
		{Name: "w1", Address: "10.0.0.2", Nics: map[string]string{"eth0": "10.0.0.2", "eth1": "10.1.0.2"}},
		{Name: "w2", Address: "10.0.0.3", Nics: map[string]string{"eth0": "10.0.0.3", "eth1": "10.1.0.3"}},
	}
}

func TestBuildFullMeshPlanOrderAndCommands(t *testing.T) {
	plan, err := BuildFullMeshPlan(pairTestNodes(), map[string]any{"nic": "eth0"}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Tests) != 6 {
		t.Fatalf("tests = %d, want 6", len(plan.Tests))
	}
	if plan.Port != 5001 || plan.Streams != 32 || plan.ThresholdPercent != 90 || plan.DurationSec != 5 {
		t.Fatalf("defaults = %+v", plan)
	}
	want := []struct {
		client, server string
		reverse        bool
		from, to       string
		cmd            string
	}{
		{"ctl", "w1", false, "ctl", "w1", "iperf -c 10.0.0.2 -B 10.0.0.1 -i 1 -t 5 -P 32 -p 5001 -f m"},
		{"ctl", "w1", true, "w1", "ctl", "iperf -c 10.0.0.2 -B 10.0.0.1 -i 1 -t 5 -P 32 -p 5001 -f m -R"},
		{"ctl", "w2", false, "ctl", "w2", "iperf -c 10.0.0.3 -B 10.0.0.1 -i 1 -t 5 -P 32 -p 5001 -f m"},
		{"ctl", "w2", true, "w2", "ctl", "iperf -c 10.0.0.3 -B 10.0.0.1 -i 1 -t 5 -P 32 -p 5001 -f m -R"},
		{"w1", "w2", false, "w1", "w2", "iperf -c 10.0.0.3 -B 10.0.0.2 -i 1 -t 5 -P 32 -p 5001 -f m"},
		{"w1", "w2", true, "w2", "w1", "iperf -c 10.0.0.3 -B 10.0.0.2 -i 1 -t 5 -P 32 -p 5001 -f m -R"},
	}
	for i, w := range want {
		got := plan.Tests[i]
		if got.Index != i+1 || got.Total != 6 || got.Client != w.client || got.Server != w.server || got.Reverse != w.reverse || got.Source() != w.from || got.Target() != w.to || got.Command != w.cmd {
			t.Errorf("test[%d] = %+v, command %q", i, got, got.Command)
		}
	}
}

func TestBuildFullMeshPlanMultipleNICsAndOptions(t *testing.T) {
	plan, err := BuildFullMeshPlan(pairTestNodes(), map[string]any{
		"nics": []string{"eth0", "eth1"}, "port": 5201, "streams": 8, "thresholdPercent": 85, "mode": "full-mesh-serial",
	}, 1500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Tests) != 12 || len(plan.NICs) != 2 || plan.Port != 5201 || plan.Streams != 8 || plan.ThresholdPercent != 85 || plan.DurationSec != 2 {
		t.Fatalf("plan = %+v (tests=%d)", plan, len(plan.Tests))
	}
	// All eth0 directions come before eth1, and the reverse test of the
	// second pair uses the server node's address for the iperf connection.
	if plan.Tests[4].NIC != "eth0" || plan.Tests[6].NIC != "eth1" || plan.Tests[6].Source() != "ctl" || plan.Tests[6].Target() != "w1" {
		t.Errorf("order = %+v", plan.Tests)
	}
	if !strings.Contains(plan.Tests[6].Command, "-c 10.1.0.2 -B 10.1.0.1") {
		t.Errorf("eth1 forward command = %q", plan.Tests[6].Command)
	}
}

func TestBuildFullMeshPlanCommaSeparatedNICsOption(t *testing.T) {
	plan, err := BuildFullMeshPlan(pairTestNodes(), map[string]any{"nics": "eth0, eth1"}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.NICs) != 2 || plan.NICs[0] != "eth0" || plan.NICs[1] != "eth1" || len(plan.Tests) != 12 {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestBuildFullMeshPlanValidation(t *testing.T) {
	nodes := pairTestNodes()
	cases := []struct {
		name    string
		nodes   []PairNode
		options map[string]any
		want    string
	}{
		{"one node", nodes[:1], nil, "at least 2 nodes"},
		{"loopback control", func() []PairNode {
			n := append([]PairNode(nil), nodes...)
			n[0] = PairNode{Name: "auto", Address: "127.0.0.1", IsControl: true, Nics: map[string]string{"eth0": "127.0.0.1"}}
			return n
		}(), nil, "loopback/unreachable"},
		{"missing nic", func() []PairNode {
			n := append([]PairNode(nil), nodes...)
			n[1] = PairNode{Name: "w1", Address: "10.0.0.2", Nics: map[string]string{"eth0": "10.0.0.2"}}
			return n
		}(), map[string]any{"nic": "eth1"}, "no address for NIC eth1"},
		{"bad address", func() []PairNode {
			n := append([]PairNode(nil), nodes...)
			n[1] = PairNode{Name: "w1", Address: "10.0.0.2", Nics: map[string]string{"eth0": "not-an-ip"}}
			return n
		}(), nil, "not a valid IP"},
		{"nic and nics", nodes, map[string]any{"nic": "eth0", "nics": []string{"eth1"}}, "mutually exclusive"},
		{"duplicate nic", nodes, map[string]any{"nics": []string{"eth0", "eth0"}}, "duplicate NIC"},
		{"bad port", nodes, map[string]any{"port": 70000}, "out of range"},
		{"bad streams", nodes, map[string]any{"streams": 0}, "streams must be >= 1"},
		{"bad threshold", nodes, map[string]any{"thresholdPercent": 0}, "out of range"},
		{"bad mode", nodes, map[string]any{"mode": "parallel"}, "unsupported mode"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := BuildFullMeshPlan(tc.nodes, tc.options, time.Second)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestFindingsFromPairs(t *testing.T) {
	if got := FindingsFromPairs([]PairResult{{Verdict: Pass, UtilizationPercent: 95}}); len(got) != 0 {
		t.Fatalf("pass findings = %+v", got)
	}
	findings := FindingsFromPairs([]PairResult{
		{NIC: "eth0", From: "a", To: "b", UtilizationPercent: 81.2, BaselineMbps: 10000, ThresholdPercent: 90, Verdict: Fail, Note: "below 90% target"},
		{NIC: "eth1", From: "a", To: "c", Verdict: Skip, Note: "ethtool: no valid Speed on a eth1 (retest required)"},
	})
	if len(findings) != 2 || findings[0].Verdict != Fail || findings[0].Metric != "iperf2_pair" || findings[0].Expected != ">= 90% of negotiated link speed" || !findings[0].ActualOK {
		t.Errorf("findings = %+v", findings)
	}
	if findings[1].Verdict != Skip || findings[1].ActualOK {
		t.Errorf("skip finding = %+v", findings[1])
	}
}
