// Package pluginmain is the entry point helper for plugin executables. A
// plugin repository builds one binary per plugin with:
//
//	func main() { pluginmain.Main(cpu.New) }
//
// The binary supports two subcommands:
//
//	describe  prints the human-readable command description for a request
//	collect   runs the plugin's Collect and streams NDJSON events to stdout
//	server    runs a pairwise check's shared server until stopped
//	client    runs one directed pairwise client test
package pluginmain

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
)

// Main dispatches the plugin subcommand and exits non-zero on failure.
func Main(factory func() plugin.Plugin) {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: snc-plugin-<name> <describe|collect|server|client>")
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
	case "server":
		runServer(p, req)
	case "client":
		runClient(p, req)
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n", os.Args[1])
		os.Exit(2)
	}
}

func newEmitter() func(plugin.Event) {
	var mu sync.Mutex
	return func(ev plugin.Event) {
		b, _ := json.Marshal(ev)
		mu.Lock()
		fmt.Fprintln(os.Stdout, string(b))
		mu.Unlock()
	}
}

func newEnv(req plugin.Request, emit func(plugin.Event)) *plugin.Env {
	exec := node.NewLocal(req.Node)
	return &plugin.Env{
		Node:         node.Node{Name: req.Node},
		Exec:         exec,
		Profile:      req.Profile,
		Duration:     req.Duration,
		Options:      req.Options,
		RunID:        req.RunID,
		IsControl:    req.IsControl,
		PluginBinary: os.Args[0],
		Ready: func() {
			emit(plugin.Event{Type: plugin.EventReady})
		},
		Report: func(metric string, value float64) {
			emit(plugin.Event{Type: plugin.EventMetric, Metric: metric, Value: value})
		},
		Logf: func(format string, args ...any) {
			emit(plugin.Event{Type: plugin.EventLog, Message: fmt.Sprintf(format, args...)})
		},
	}
}

func runCollect(p plugin.Plugin, req plugin.Request) {
	emit := newEmitter()
	env := newEnv(req, emit)
	data, err := p.Collect(context.Background(), env)
	if err != nil {
		emit(plugin.Event{Type: plugin.EventError, Message: err.Error()})
		os.Exit(1)
	}
	emit(plugin.Event{Type: plugin.EventResult, Data: &data})
}

func runServer(p plugin.Plugin, req plugin.Request) {
	emit := newEmitter()
	env := newEnv(req, emit)
	sp, ok := p.(plugin.PairServerPlugin)
	if !ok {
		emit(plugin.Event{Type: plugin.EventError, Message: fmt.Sprintf("plugin %q does not support pairwise server mode", p.Descriptor().Name)})
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := sp.Serve(ctx, env); err != nil {
		emit(plugin.Event{Type: plugin.EventError, Message: err.Error()})
		os.Exit(1)
	}
}

func runClient(p plugin.Plugin, req plugin.Request) {
	emit := newEmitter()
	env := newEnv(req, emit)
	cp, ok := p.(plugin.PairClientPlugin)
	if !ok {
		emit(plugin.Event{Type: plugin.EventError, Message: fmt.Sprintf("plugin %q does not support pairwise client mode", p.Descriptor().Name)})
		os.Exit(1)
	}
	if req.Pair == nil {
		emit(plugin.Event{Type: plugin.EventError, Message: "pairwise client request is missing pair test"})
		os.Exit(1)
	}
	data, err := cp.Client(context.Background(), env, *req.Pair)
	if err != nil {
		emit(plugin.Event{Type: plugin.EventError, Message: err.Error()})
		os.Exit(1)
	}
	emit(plugin.Event{Type: plugin.EventResult, Data: &data})
}
