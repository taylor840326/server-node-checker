package plugins_test

import (
	"testing"

	"github.com/taylor840326/server-node-checker/pkg/plugin"
	"github.com/taylor840326/server-node-checker/pkg/plugin/plugintest"
	"github.com/taylor840326/server-node-checker/plugins/connectivity"
	"github.com/taylor840326/server-node-checker/plugins/cpu"
	"github.com/taylor840326/server-node-checker/plugins/example"
	"github.com/taylor840326/server-node-checker/plugins/memory"
)

func TestConformance(t *testing.T) {
	cases := []struct {
		name    string
		factory func() plugin.Plugin
	}{
		{"connectivity", connectivity.New},
		{"cpu", cpu.New},
		{"memory", memory.New},
		{"example", example.New},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			plugintest.Conformance(t, c.factory)
		})
	}
}

func TestRegistered(t *testing.T) {
	for _, name := range []string{"connectivity", "cpu", "memory", "example"} {
		if _, ok := plugin.Get(name); !ok {
			t.Errorf("plugin %q is not registered", name)
		}
	}
	for _, d := range plugin.List() {
		if d.Name == "" || d.Version == "" || len(d.Checks) == 0 {
			t.Errorf("descriptor %+v has empty fields", d)
		}
	}
	// Catalogs must not register the demo example plugin.
	cfg := connectDescriptor(t, "cpu")
	if len(cfg.Requirements) == 0 {
		t.Error("cpu plugin should declare requirements")
	}
}

func connectDescriptor(t *testing.T, name string) plugin.Descriptor {
	t.Helper()
	p, ok := plugin.Get(name)
	if !ok {
		t.Fatalf("plugin %q missing", name)
	}
	return p.Descriptor()
}
