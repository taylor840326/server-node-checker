package pluginrepo

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
)

// PlanPairwise implements plugin.PairwiseExecutor using the plugin's
// declarative full-mesh plan. Non-pairwise plugins return plugin.ErrNotPairwise
// so the runner keeps the legacy per-node collect path.
func (p *ExternalPlugin) PlanPairwise(nodes []plugin.PairNode, options map[string]any, duration time.Duration) (plugin.PairPlan, error) {
	if !p.desc.Pairwise {
		return plugin.PairPlan{}, plugin.ErrNotPairwise
	}
	return plugin.BuildFullMeshPlan(nodes, options, duration)
}

// StartPairServer starts the plugin binary in server mode on env's node and
// returns a handle that waits for the ready event and stops the process tree.
func (p *ExternalPlugin) StartPairServer(ctx context.Context, env *plugin.Env) (plugin.PairServerHandle, error) {
	if env.PluginBinary == "" {
		return nil, fmt.Errorf("plugin %s: no plugin binary path on node %s", p.desc.Name, env.Node.Name)
	}
	req := plugin.Request{
		ProtocolVersion: plugin.ProtocolVersion,
		Node:            env.Node.Name,
		Profile:         env.Profile,
		Duration:        env.Duration,
		Options:         env.Options,
		RunID:           env.RunID,
		IsControl:       env.IsControl,
		Operation:       plugin.OperationServer,
	}
	enc, err := plugin.EncodeRequest(req)
	if err != nil {
		return nil, err
	}
	h := &pairServerHandle{
		name: p.desc.Name, node: env.Node.Name,
		ready: make(chan struct{}), exit: make(chan node.Result, 1),
	}
	onLine := func(line string) {
		line = strings.TrimSpace(line)
		if line == "" {
			return
		}
		var ev plugin.Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			h.setErr(fmt.Sprintf("invalid plugin output line: %v", err))
			return
		}
		switch ev.Type {
		case plugin.EventReady:
			h.markReady()
		case plugin.EventLog:
			if env.Logf != nil {
				env.Logf("%s", ev.Message)
			}
		case plugin.EventMetric:
			if env.Report != nil {
				env.Report(ev.Metric, ev.Value)
			}
		case plugin.EventError:
			h.setErr(ev.Message)
			h.markReady()
		}
	}
	raw, err := env.Exec.Start(ctx, []string{env.PluginBinary, "server"}, node.RunOptions{
		Sudo: false,
		Env:  map[string]string{"SNC_REQUEST_B64": enc},
	}, onLine)
	if err != nil {
		return nil, fmt.Errorf("plugin %s: start server on node %s: %w", p.desc.Name, env.Node.Name, err)
	}
	h.raw = raw
	go func() {
		res := raw.Wait()
		h.exit <- res
		close(h.exit)
	}()
	return h, nil
}

type pairServerHandle struct {
	name  string
	node  string
	raw   node.Handle
	ready chan struct{}
	exit  chan node.Result

	once    sync.Once
	mu      sync.Mutex
	errText string
}

func (h *pairServerHandle) markReady() { h.once.Do(func() { close(h.ready) }) }

func (h *pairServerHandle) setErr(msg string) {
	h.mu.Lock()
	if h.errText == "" {
		h.errText = strings.TrimSpace(msg)
	}
	h.mu.Unlock()
}

// WaitReady waits for the plugin to announce readiness, for the process to
// exit early, or for ctx to expire.
func (h *pairServerHandle) WaitReady(ctx context.Context) error {
	select {
	case <-h.ready:
		h.mu.Lock()
		errText := h.errText
		h.mu.Unlock()
		if errText != "" {
			return fmt.Errorf("plugin %s server on node %s: %s", h.name, h.node, errText)
		}
		return nil
	case res := <-h.exit:
		h.mu.Lock()
		errText := h.errText
		h.mu.Unlock()
		if errText != "" {
			return fmt.Errorf("plugin %s server on node %s: %s", h.name, h.node, errText)
		}
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = strings.TrimSpace(res.Stdout)
		}
		if msg != "" {
			return fmt.Errorf("plugin %s server on node %s exited %d before ready: %s", h.name, h.node, res.ExitCode, msg)
		}
		return fmt.Errorf("plugin %s server on node %s exited %d before ready", h.name, h.node, res.ExitCode)
	case <-ctx.Done():
		return fmt.Errorf("plugin %s server on node %s not ready: %w", h.name, h.node, ctx.Err())
	}
}

// Stop terminates the server process tree.
func (h *pairServerHandle) Stop() error {
	return h.raw.Stop()
}

// RunPairClient runs one directed client test on env's node.
func (p *ExternalPlugin) RunPairClient(ctx context.Context, env *plugin.Env, test plugin.PairTest) (plugin.Data, error) {
	if env.PluginBinary == "" {
		return plugin.Data{}, fmt.Errorf("plugin %s: no plugin binary path on node %s", p.desc.Name, env.Node.Name)
	}
	req := plugin.Request{
		ProtocolVersion: plugin.ProtocolVersion,
		Node:            env.Node.Name,
		Profile:         env.Profile,
		Duration:        env.Duration,
		Options:         env.Options,
		RunID:           env.RunID,
		IsControl:       env.IsControl,
		Operation:       plugin.OperationClient,
		Pair:            &test,
	}
	enc, err := plugin.EncodeRequest(req)
	if err != nil {
		return plugin.Data{}, err
	}
	var (
		mu       sync.Mutex
		data     plugin.Data
		gotRes   bool
		evErr    string
		parseErr error
	)
	onLine := func(line string) {
		line = strings.TrimSpace(line)
		if line == "" {
			return
		}
		var ev plugin.Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			mu.Lock()
			if parseErr == nil {
				parseErr = fmt.Errorf("invalid plugin output line: %v", err)
			}
			mu.Unlock()
			return
		}
		mu.Lock()
		switch ev.Type {
		case plugin.EventMetric:
			mu.Unlock()
			if env.Report != nil {
				env.Report(ev.Metric, ev.Value)
			}
			return
		case plugin.EventLabel:
			if data.Labels == nil {
				data.Labels = map[string]string{}
			}
			data.Labels[ev.Key] = ev.Text
		case plugin.EventEvidence:
			data.Evidence = ev.Text
		case plugin.EventLog:
			msg := ev.Message
			mu.Unlock()
			if env.Logf != nil {
				env.Logf("%s", msg)
			}
			return
		case plugin.EventResult:
			if ev.Data != nil {
				data = *ev.Data
			}
			gotRes = true
		case plugin.EventError:
			evErr = ev.Message
		}
		mu.Unlock()
	}
	h, err := env.Exec.Start(ctx, []string{env.PluginBinary, "client"}, node.RunOptions{
		Sudo: false,
		Env:  map[string]string{"SNC_REQUEST_B64": enc},
	}, onLine)
	if err != nil {
		return plugin.Data{}, fmt.Errorf("plugin %s: start client on node %s: %w", p.desc.Name, env.Node.Name, err)
	}
	res := h.Wait()
	mu.Lock()
	defer mu.Unlock()
	if evErr != "" {
		return plugin.Data{}, fmt.Errorf("plugin %s on node %s: %s", p.desc.Name, env.Node.Name, evErr)
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = strings.TrimSpace(res.Stdout)
		}
		if msg != "" {
			return plugin.Data{}, fmt.Errorf("plugin %s on node %s exited %d: %s", p.desc.Name, env.Node.Name, res.ExitCode, msg)
		}
		return plugin.Data{}, fmt.Errorf("plugin %s on node %s exited %d", p.desc.Name, env.Node.Name, res.ExitCode)
	}
	if parseErr != nil {
		return plugin.Data{}, fmt.Errorf("plugin %s: %w", p.desc.Name, parseErr)
	}
	if !gotRes {
		return plugin.Data{}, fmt.Errorf("plugin %s on node %s produced no result", p.desc.Name, env.Node.Name)
	}
	return data, nil
}
