package plugin

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/node"
)

type ethtoolFakeExec struct {
	outputs map[string]node.Result
	calls   []string
}

func (f *ethtoolFakeExec) Name() string { return "fake" }
func (f *ethtoolFakeExec) Run(_ context.Context, argv []string, _ node.RunOptions) (node.Result, error) {
	f.calls = append(f.calls, strings.Join(argv, " "))
	if len(argv) >= 2 {
		if r, ok := f.outputs[argv[1]]; ok {
			return r, nil
		}
	}
	return node.Result{ExitCode: 1, Stderr: "Cannot get device settings: No such device"}, nil
}
func (f *ethtoolFakeExec) Start(context.Context, []string, node.RunOptions, func(string)) (node.Handle, error) {
	return nil, errors.New("not implemented")
}
func (f *ethtoolFakeExec) Copy(context.Context, string, string, fs.FileMode) error { return nil }
func (f *ethtoolFakeExec) Close() error                                            { return nil }

func TestProbeEthtoolSpeedNICForms(t *testing.T) {
	speedOut := func(s string) node.Result {
		return node.Result{ExitCode: 0, Stdout: "Settings for eth0:\n\tSpeed: " + s + "\n"}
	}
	cases := []struct {
		name      string
		nic       string
		outputs   map[string]node.Result
		wantMbps  float64
		wantNote  string
		wantCalls []string
	}{
		{"bond", "bond0", map[string]node.Result{"bond0": speedOut("10000Mb/s")}, 10000, "", []string{"ethtool bond0"}},
		{"veth suffix stripped", "eth0@if7", map[string]node.Result{"eth0": speedOut("25000Mb/s")}, 25000, "", []string{"ethtool eth0"}},
		{"vlan direct", "eth0.3100", map[string]node.Result{"eth0.3100": speedOut("10000Mb/s"), "eth0": speedOut("25000Mb/s")}, 10000, "", []string{"ethtool eth0.3100"}},
		{"vlan parent fallback", "eth0.3100", map[string]node.Result{"eth0": speedOut("25000Mb/s")}, 25000, "", []string{"ethtool eth0.3100", "ethtool eth0"}},
		{"vlan nested fallback", "eth0.100.200", map[string]node.Result{"eth0": speedOut("10000Mb/s")}, 10000, "", []string{"ethtool eth0.100.200", "ethtool eth0.100", "ethtool eth0"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &ethtoolFakeExec{outputs: tc.outputs}
			mbps, note := ProbeEthtoolSpeed(context.Background(), f, "n1", tc.nic, time.Second)
			if mbps != tc.wantMbps || note != tc.wantNote {
				t.Fatalf("got (%v, %q), want (%v, %q)", mbps, note, tc.wantMbps, tc.wantNote)
			}
			if strings.Join(f.calls, "|") != strings.Join(tc.wantCalls, "|") {
				t.Fatalf("calls = %v, want %v", f.calls, tc.wantCalls)
			}
		})
	}
}

func TestProbeEthtoolSpeedVLANFailureNote(t *testing.T) {
	f := &ethtoolFakeExec{outputs: map[string]node.Result{}}
	mbps, note := ProbeEthtoolSpeed(context.Background(), f, "n1", "eth0.3100", time.Second)
	if mbps != 0 || !strings.Contains(note, "tried eth0.3100, eth0") {
		t.Fatalf("got (%v, %q)", mbps, note)
	}
	if len(f.calls) != 2 {
		t.Fatalf("calls = %v", f.calls)
	}
}
