// Package pluginmain is the entry point helper for plugin executables. A
// plugin repository builds one binary per plugin with:
//
//	func main() { pluginmain.Main(cpu.New) }
//
// The binary supports two subcommands:
//
//	describe  prints the human-readable command description for a request
//	collect   runs the plugin's Collect and streams NDJSON events to stdout
package pluginmain

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"

	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
)

// Main dispatches the plugin subcommand and exits non-zero on failure.
func Main(factory func() plugin.Plugin) {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: snc-plugin-<name> <describe|collect>")
		os.Exit(2)
	}
	p := factory()
	req, err := plugin.DecodeRequest(os.Getenv("SNC_REQUEST_B64"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "describe":
		if d, ok := p.(plugin.Describer); ok {
			fmt.Println(d.Describe(req.Options, req.Duration))
			return
		}
		fmt.Println(p.Descriptor().Description)
	case "collect":
		runCollect(p, req)
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n", os.Args[1])
		os.Exit(2)
	}
}

func runCollect(p plugin.Plugin, req plugin.Request) {
	var mu sync.Mutex
	emit := func(ev plugin.Event) {
		b, _ := json.Marshal(ev)
		mu.Lock()
		fmt.Fprintln(os.Stdout, string(b))
		mu.Unlock()
	}
	exec := node.NewLocal(req.Node)
	env := &plugin.Env{
		Node:         node.Node{Name: req.Node},
		Exec:         exec,
		Profile:      req.Profile,
		Duration:     req.Duration,
		Options:      req.Options,
		RunID:        req.RunID,
		IsControl:    req.IsControl,
		PluginBinary: os.Args[0],
		Report: func(metric string, value float64) {
			emit(plugin.Event{Type: plugin.EventMetric, Metric: metric, Value: value})
		},
		Logf: func(format string, args ...any) {
			emit(plugin.Event{Type: plugin.EventLog, Message: fmt.Sprintf(format, args...)})
		},
	}
	data, err := p.Collect(context.Background(), env)
	if err != nil {
		emit(plugin.Event{Type: plugin.EventError, Message: err.Error()})
		os.Exit(1)
	}
	emit(plugin.Event{Type: plugin.EventResult, Data: &data})
}
