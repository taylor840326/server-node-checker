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

func TestBuildFullMeshPlanNICNameFormsAndCIDR(t *testing.T) {
	nodes := []PairNode{
		{Name: "a", Nics: map[string]string{"bond0": "10.0.10.1/24", "eth0@if7": "192.168.50.1/24", "eth1.3100": "10.0.30.1/24"}},
		{Name: "b", Nics: map[string]string{"bond0": "10.0.10.2/24", "eth0@if7": "192.168.50.2/24", "eth1.3100": "10.0.30.2/24"}},
	}
	// Same-device with a bond, a veth display name and a VLAN; default /24
	// when only an IP is given.
	plan, err := BuildFullMeshPlan(nodes, map[string]any{"nics": []string{"bond0", "eth0@if7", "eth1.3100"}}, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if plan.PairMode != "same-device" || len(plan.Tests) != 6 || len(plan.NICs) != 3 {
		t.Fatalf("plan = %+v", plan)
	}
	// Plain IPs default to /24.
	plain := []PairNode{
		{Name: "a", Nics: map[string]string{"bond0": "10.9.0.1"}},
		{Name: "b", Nics: map[string]string{"bond0": "10.9.0.2"}},
	}
	if p, err := BuildFullMeshPlan(plain, map[string]any{"nic": "bond0"}, time.Second); err != nil || len(p.Tests) != 2 {
		t.Fatalf("plain IP plan: %v %+v", err, p)
	}
}

func TestBuildFullMeshPlanCrossDevice(t *testing.T) {
	nodes := []PairNode{
		{Name: "a", Nics: map[string]string{"bond0": "10.0.10.1/24", "eth1.3100": "10.0.30.1/24"}},
		{Name: "b", Nics: map[string]string{"bond0": "10.0.10.2/24", "eth1.3100": "10.0.20.2/24"}},
	}
	plan, err := BuildFullMeshPlan(nodes, map[string]any{"pairMode": "cross-device"}, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if plan.PairMode != "cross-device" || len(plan.Tests) != 4 {
		t.Fatalf("plan = %+v (tests=%d)", plan, len(plan.Tests))
	}
	if len(plan.NICs) != 2 || plan.NICs[0] != "bond0" || plan.NICs[1] != "eth1.3100" {
		t.Errorf("nics = %v", plan.NICs)
	}
	// bond0(a) -> eth1.3100(b) forward/reverse, then eth1.3100(a) -> bond0(b).
	if t0 := plan.Tests[0]; t0.ClientNIC != "bond0" || t0.ServerNIC != "eth1.3100" || t0.NIC != "bond0" || t0.Reverse || t0.Source() != "a" || t0.Target() != "b" {
		t.Errorf("test[0] = %+v", t0)
	} else if !strings.Contains(t0.Command, "-c 10.0.20.2 -B 10.0.10.1") {
		t.Errorf("test[0] command = %q", t0.Command)
	}
	if t1 := plan.Tests[1]; t1.ClientNIC != "bond0" || t1.ServerNIC != "eth1.3100" || t1.NIC != "eth1.3100" || !t1.Reverse || t1.Source() != "b" || t1.Target() != "a" {
		t.Errorf("test[1] = %+v", t1)
	}
	if t2 := plan.Tests[2]; t2.ClientNIC != "eth1.3100" || t2.ServerNIC != "bond0" || t2.NIC != "eth1.3100" || t2.Reverse || t2.Source() != "a" {
		t.Errorf("test[2] = %+v", t2)
	}
	if t3 := plan.Tests[3]; t3.ClientNIC != "eth1.3100" || t3.ServerNIC != "bond0" || t3.NIC != "bond0" || !t3.Reverse || t3.Source() != "b" {
		t.Errorf("test[3] = %+v", t3)
	}
	// Explicit nics subset in cross mode.
	sub, err := BuildFullMeshPlan(nodes, map[string]any{"pairMode": "cross-device", "nics": []string{"bond0", "eth1.3100"}}, time.Second)
	if err != nil || len(sub.Tests) != 4 {
		t.Fatalf("explicit cross plan: %v %+v", err, sub)
	}
}

func TestBuildFullMeshPlanNewValidation(t *testing.T) {
	nodes := pairTestNodes()
	cases := []struct {
		name    string
		nodes   []PairNode
		options map[string]any
		want    string
	}{
		{"bad pairMode", nodes, map[string]any{"pairMode": "mesh"}, "unsupported pairMode"},
		{"bad baseline", nodes, map[string]any{"baselineMbps": -1}, "baselineMbps must be > 0"},
		{"bad baseline map", nodes, map[string]any{"baselineMbps": map[string]any{"eth0": "fast"}}, "baselineMbps.eth0"},
		{"same-device subnet mismatch", []PairNode{
			{Name: "a", Nics: map[string]string{"eth0": "10.0.1.1/24"}},
			{Name: "b", Nics: map[string]string{"eth0": "10.0.2.1/24"}},
		}, map[string]any{"nic": "eth0"}, "not in the same subnet"},
		{"cross no distinct pairs", []PairNode{
			{Name: "a", Nics: map[string]string{"eth0": "10.0.1.1/24"}},
			{Name: "b", Nics: map[string]string{"eth0": "10.0.1.2/24"}},
		}, map[string]any{"pairMode": "cross-device"}, "no NIC pairs found"},
		{"cross selected nic missing", []PairNode{
			{Name: "a", Nics: map[string]string{"eth0": "10.0.1.1/24", "eth1": "10.0.2.1/24"}},
			{Name: "b", Nics: map[string]string{"eth0": "10.0.1.2/24"}},
		}, map[string]any{"pairMode": "cross-device", "nics": []string{"eth1"}}, "none of the selected NICs"},
		{"cross node no configured nics", []PairNode{
			{Name: "a", Nics: map[string]string{"eth0": "10.0.1.1/24"}},
			{Name: "b"},
		}, map[string]any{"pairMode": "cross-device"}, "has no configured nics"},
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

func TestBaselineOverride(t *testing.T) {
	if _, ok, err := BaselineOverride(map[string]any{}, "eth0"); err != nil || ok {
		t.Fatalf("absent = %v %v", ok, err)
	}
	if v, ok, err := BaselineOverride(map[string]any{"baselineMbps": 25000}, "eth0"); err != nil || !ok || v != 25000 {
		t.Fatalf("scalar = %v %v %v", v, ok, err)
	}
	if v, ok, err := BaselineOverride(map[string]any{"baselineMbps": map[string]any{"eth0@if7": 10000}}, "eth0"); err != nil || !ok || v != 10000 {
		t.Fatalf("normalized lookup = %v %v %v", v, ok, err)
	}
	if _, _, err := BaselineOverride(map[string]any{"baselineMbps": map[string]any{"eth0": 0}}, "eth0"); err == nil {
		t.Fatalf("zero map value should fail")
	}
}
