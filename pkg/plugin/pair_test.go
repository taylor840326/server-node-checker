package plugin

import (
	"strings"
	"testing"
	"time"
)

func pairTestNodes() []PairNode {
	return []PairNode{
		{Name: "ctl", Address: "10.0.0.1", IsControl: true},
		{Name: "w1", Address: "10.0.0.2"},
		{Name: "w2", Address: "10.0.0.3"},
	}
}

func pairNICsOptions(nics map[string]map[string]string, extra map[string]any) map[string]any {
	opts := map[string]any{}
	for k, v := range extra {
		opts[k] = v
	}
	byNode := map[string]any{}
	for node, m := range nics {
		byNIC := map[string]any{}
		for nic, addr := range m {
			byNIC[nic] = addr
		}
		byNode[node] = byNIC
	}
	opts["nics"] = byNode
	return opts
}

func defaultTestNICs() map[string]map[string]string {
	return map[string]map[string]string{
		"ctl": {"eth0": "10.0.0.1", "eth1": "10.1.0.1"},
		"w1":  {"eth0": "10.0.0.2", "eth1": "10.1.0.2"},
		"w2":  {"eth0": "10.0.0.3", "eth1": "10.1.0.3"},
	}
}

func eth0TestNICs() map[string]map[string]string {
	return map[string]map[string]string{
		"ctl": {"eth0": "10.0.0.1"},
		"w1":  {"eth0": "10.0.0.2"},
		"w2":  {"eth0": "10.0.0.3"},
	}
}

func TestBuildFullMeshPlanOrderAndCommands(t *testing.T) {
	plan, err := BuildFullMeshPlan(pairTestNodes(), pairNICsOptions(eth0TestNICs(), nil), 5*time.Second)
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
	plan, err := BuildFullMeshPlan(pairTestNodes(), pairNICsOptions(defaultTestNICs(), map[string]any{
		"port": 5201, "streams": 8, "thresholdPercent": 85, "mode": "full-mesh-serial",
	}), 1500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Tests) != 12 || len(plan.NICs) != 2 || plan.Port != 5201 || plan.Streams != 8 || plan.ThresholdPercent != 85 || plan.DurationSec != 2 {
		t.Fatalf("plan = %+v (tests=%d)", plan, len(plan.Tests))
	}
	if len(plan.NICs) != 2 || plan.NICs[0] != "eth0" || plan.NICs[1] != "eth1" {
		t.Fatalf("nics = %v", plan.NICs)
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

func TestBuildFullMeshPlanRejectsLegacyNICOptions(t *testing.T) {
	nodes := pairTestNodes()
	valid := pairNICsOptions(eth0TestNICs(), nil)
	cases := []struct {
		name    string
		options map[string]any
		want    string
	}{
		{"deprecated nic", map[string]any{"nic": "eth0", "nics": valid["nics"]}, "option nic is deprecated"},
		{"deprecated nic only", map[string]any{"nic": "eth0"}, "option nic is deprecated"},
		{"list nics", map[string]any{"nics": []string{"eth0"}}, "must be a map of node name -> NIC name -> address"},
		{"string nics", map[string]any{"nics": "eth0"}, "must be a map of node name -> NIC name -> address"},
		{"missing nics", map[string]any{}, "options.nics is required"},
		{"nested string", map[string]any{"nics": map[string]any{"ctl": "eth0"}}, "options.nics.ctl must be a map"},
		{"unknown node", map[string]any{"nics": map[string]any{"ctl": map[string]any{"eth0": "10.0.0.1"}, "w1": map[string]any{"eth0": "10.0.0.2"}, "w2": map[string]any{"eth0": "10.0.0.3"}, "w3": map[string]any{"eth0": "10.0.0.4"}}}, "unknown node \"w3\""},
		{"missing node", map[string]any{"nics": map[string]any{"ctl": map[string]any{"eth0": "10.0.0.1"}, "w1": map[string]any{"eth0": "10.0.0.2"}}}, "options.nics is missing node \"w2\""},
		{"empty node map", map[string]any{"nics": map[string]any{"ctl": map[string]any{}, "w1": map[string]any{"eth0": "10.0.0.2"}, "w2": map[string]any{"eth0": "10.0.0.3"}}}, "must configure at least one NIC"},
		{"empty nic name", map[string]any{"nics": map[string]any{"ctl": map[string]any{" ": "10.0.0.1"}, "w1": map[string]any{"eth0": "10.0.0.2"}, "w2": map[string]any{"eth0": "10.0.0.3"}}}, "NIC name must not be empty"},
		{"non string addr", map[string]any{"nics": map[string]any{"ctl": map[string]any{"eth0": 10}, "w1": map[string]any{"eth0": "10.0.0.2"}, "w2": map[string]any{"eth0": "10.0.0.3"}}}, "must be an IP or IP/prefix string"},
		{"empty addr", map[string]any{"nics": map[string]any{"ctl": map[string]any{"eth0": ""}, "w1": map[string]any{"eth0": "10.0.0.2"}, "w2": map[string]any{"eth0": "10.0.0.3"}}}, "address must not be empty"},
		{"bad addr", map[string]any{"nics": map[string]any{"ctl": map[string]any{"eth0": "10.0.0.1"}, "w1": map[string]any{"eth0": "not-an-ip"}, "w2": map[string]any{"eth0": "10.0.0.3"}}}, "not a valid IP"},
		{"same-device missing NIC on node", map[string]any{"nics": map[string]any{"ctl": map[string]any{"eth0": "10.0.0.1", "eth1": "10.1.0.1"}, "w1": map[string]any{"eth0": "10.0.0.2"}, "w2": map[string]any{"eth0": "10.0.0.3", "eth1": "10.1.0.3"}}}, "node \"w1\" has no address for NIC eth1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := BuildFullMeshPlan(nodes, tc.options, time.Second)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestBuildFullMeshPlanValidation(t *testing.T) {
	nodes := pairTestNodes()
	valid := pairNICsOptions(eth0TestNICs(), nil)
	withExtra := func(extra map[string]any) map[string]any {
		m := map[string]any{"nics": valid["nics"]}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	loopbackNICs := map[string]map[string]string{"ctl": {"eth0": "127.0.0.1"}, "w1": {"eth0": "10.0.0.2"}, "w2": {"eth0": "10.0.0.3"}}
	loopbackNodes := append([]PairNode(nil), nodes...)
	loopbackNodes[0].Address = "127.0.0.1"
	cases := []struct {
		name    string
		nodes   []PairNode
		options map[string]any
		want    string
	}{
		{"one node", nodes[:1], valid, "at least 2 nodes"},
		{"loopback control", loopbackNodes, pairNICsOptions(loopbackNICs, nil), "loopback/unreachable"},
		{"loopback worker", nodes, pairNICsOptions(map[string]map[string]string{"ctl": {"eth0": "10.0.0.1"}, "w1": {"eth0": "127.0.0.1"}, "w2": {"eth0": "10.0.0.3"}}, nil), "loopback/unreachable"},
		{"bad port", nodes, withExtra(map[string]any{"port": 70000}), "out of range"},
		{"bad streams", nodes, withExtra(map[string]any{"streams": 0}), "streams must be >= 1"},
		{"bad threshold", nodes, withExtra(map[string]any{"thresholdPercent": 0}), "out of range"},
		{"bad mode", nodes, withExtra(map[string]any{"mode": "parallel"}), "unsupported mode"},
		{"bad pairMode", nodes, withExtra(map[string]any{"pairMode": "mesh"}), "unsupported pairMode"},
		{"bad baseline", nodes, withExtra(map[string]any{"baselineMbps": -1}), "baselineMbps must be > 0"},
		{"bad baseline map", nodes, withExtra(map[string]any{"baselineMbps": map[string]any{"eth0": "fast"}}), "baselineMbps.eth0"},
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

func TestBuildFullMeshPlanNICNameFormsAndCIDR(t *testing.T) {
	nodes := []PairNode{{Name: "a"}, {Name: "b"}}
	nics := map[string]map[string]string{
		"a": {"bond0": "10.0.10.1/24", "eth0": "192.168.50.1/24", "vlan100": "10.0.30.1/24"},
		"b": {"bond0": "10.0.10.2/24", "eth0": "192.168.50.2/24", "vlan100": "10.0.30.2/24"},
	}
	plan, err := BuildFullMeshPlan(nodes, pairNICsOptions(nics, nil), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if plan.PairMode != "same-device" || len(plan.Tests) != 6 || len(plan.NICs) != 3 {
		t.Fatalf("plan = %+v", plan)
	}
	// Plain IPs default to /24.
	plainNodes := []PairNode{{Name: "a"}, {Name: "b"}}
	plainNICs := map[string]map[string]string{"a": {"bond0": "10.9.0.1"}, "b": {"bond0": "10.9.0.2"}}
	if p, err := BuildFullMeshPlan(plainNodes, pairNICsOptions(plainNICs, nil), time.Second); err != nil || len(p.Tests) != 2 {
		t.Fatalf("plain IP plan: %v %+v", err, p)
	}
}

func TestBuildFullMeshPlanCrossDevice(t *testing.T) {
	nodes := []PairNode{{Name: "a"}, {Name: "b"}}
	nics := map[string]map[string]string{
		"a": {"bond0": "10.0.10.1/24", "eth1": "10.0.30.1/24"},
		"b": {"bond0": "10.0.10.2/24", "eth1": "10.0.20.2/24"},
	}
	plan, err := BuildFullMeshPlan(nodes, pairNICsOptions(nics, map[string]any{"pairMode": "cross-device"}), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if plan.PairMode != "cross-device" || len(plan.Tests) != 4 {
		t.Fatalf("plan = %+v (tests=%d)", plan, len(plan.Tests))
	}
	if len(plan.NICs) != 2 || plan.NICs[0] != "bond0" || plan.NICs[1] != "eth1" {
		t.Errorf("nics = %v", plan.NICs)
	}
	// bond0(a) -> eth1(b) forward/reverse, then eth1(a) -> bond0(b).
	if t0 := plan.Tests[0]; t0.ClientNIC != "bond0" || t0.ServerNIC != "eth1" || t0.NIC != "bond0" || t0.Reverse || t0.Source() != "a" || t0.Target() != "b" {
		t.Errorf("test[0] = %+v", t0)
	} else if !strings.Contains(t0.Command, "-c 10.0.20.2 -B 10.0.10.1") {
		t.Errorf("test[0] command = %q", t0.Command)
	}
	if t1 := plan.Tests[1]; t1.ClientNIC != "bond0" || t1.ServerNIC != "eth1" || t1.NIC != "eth1" || !t1.Reverse || t1.Source() != "b" || t1.Target() != "a" {
		t.Errorf("test[1] = %+v", t1)
	}
	if t2 := plan.Tests[2]; t2.ClientNIC != "eth1" || t2.ServerNIC != "bond0" || t2.NIC != "eth1" || t2.Reverse || t2.Source() != "a" {
		t.Errorf("test[2] = %+v", t2)
	}
	if t3 := plan.Tests[3]; t3.ClientNIC != "eth1" || t3.ServerNIC != "bond0" || t3.NIC != "bond0" || !t3.Reverse || t3.Source() != "b" {
		t.Errorf("test[3] = %+v", t3)
	}
	// Cross mode selects NICs by listing them per node; omitting eth1 yields
	// no cross-device pairs because only same-name bond0 remains.
	subNICs := map[string]map[string]string{"a": {"bond0": "10.0.10.1/24"}, "b": {"bond0": "10.0.10.2/24"}}
	if _, err := BuildFullMeshPlan(nodes, pairNICsOptions(subNICs, map[string]any{"pairMode": "cross-device"}), time.Second); err == nil || !strings.Contains(err.Error(), "no NIC pairs found") {
		t.Fatalf("cross single-name err = %v", err)
	}
}

func TestBuildFullMeshPlanNewValidation(t *testing.T) {
	nodes := []PairNode{{Name: "a"}, {Name: "b"}}
	cases := []struct {
		name string
		nics map[string]map[string]string
		want string
	}{
		{"same-device subnet mismatch", map[string]map[string]string{"a": {"eth0": "10.0.1.1/24"}, "b": {"eth0": "10.0.2.1/24"}}, "not in the same subnet"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := BuildFullMeshPlan(nodes, pairNICsOptions(tc.nics, nil), time.Second)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestParsePlanNICsTypedMaps(t *testing.T) {
	nodes := []PairNode{{Name: "a"}, {Name: "b"}}
	opts := map[string]any{"nics": map[string]map[string]string{
		"a": {"eth0": "10.0.0.1"},
		"b": {"eth0": "10.0.0.2"},
	}}
	got, err := parsePlanNICs(nodes, opts)
	if err != nil {
		t.Fatal(err)
	}
	if got["a"]["eth0"].ip != "10.0.0.1" || got["b"]["eth0"].ip != "10.0.0.2" {
		t.Fatalf("parsed = %+v", got)
	}
	// JSON/YAML-style nested map[string]any is also accepted.
	opts2 := map[string]any{"nics": map[string]any{
		"a": map[string]any{"eth0": "10.0.0.1"},
		"b": map[string]any{"eth0": "10.0.0.2"},
	}}
	if _, err := parsePlanNICs(nodes, opts2); err != nil {
		t.Fatal(err)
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

func TestBaselineOverride(t *testing.T) {
	if _, ok, err := BaselineOverride(map[string]any{}, "eth0"); err != nil || ok {
		t.Fatalf("absent = %v %v", ok, err)
	}
	if v, ok, err := BaselineOverride(map[string]any{"baselineMbps": 25000}, "eth0"); err != nil || !ok || v != 25000 {
		t.Fatalf("scalar = %v %v %v", v, ok, err)
	}
	if v, ok, err := BaselineOverride(map[string]any{"baselineMbps": map[string]any{"eth0": 10000}}, "eth0"); err != nil || !ok || v != 10000 {
		t.Fatalf("normalized lookup = %v %v %v", v, ok, err)
	}
	if _, _, err := BaselineOverride(map[string]any{"baselineMbps": map[string]any{"eth0": 0}}, "eth0"); err == nil {
		t.Fatalf("zero map value should fail")
	}
}
