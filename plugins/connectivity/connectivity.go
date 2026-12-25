// Package connectivity implements the framework preflight plugin. The runner
// performs the real SSH / sudo / binary-distribution / dependency checks and
// fills the check result itself; this plugin exists so the plugin registry,
// `snc plugins list` and scenario validation know the name "connectivity".
package connectivity

import (
	"context"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
)

// Descriptor is the static metadata of the connectivity plugin.
var Descriptor = plugin.Descriptor{
	Name:        "connectivity",
	Category:    "preflight",
	Version:     "1.0.0",
	Description: "Node connectivity preflight (SSH auth, sudo, binary dispatch)",
	Checks:      []string{"connectivity"},
	Order:       10,
}

// Plugin is the connectivity preflight plugin.
type Plugin struct {
	plugin.Base
}

// New returns a new connectivity plugin instance.
func New() plugin.Plugin { return &Plugin{Base: plugin.Base{Desc: Descriptor}} }

func init() { plugin.Register(New) }

// Collect performs a minimal remote liveness probe. The runner drives the
// complete preflight and does not rely on this result.
func (p *Plugin) Collect(ctx context.Context, env *plugin.Env) (plugin.Data, error) {
	res, err := env.Exec.Run(ctx, []string{"uname", "-s"}, node.RunOptions{})
	if err != nil {
		return plugin.Data{}, err
	}
	return plugin.Data{
		Metrics:  map[string]float64{"exit_code": float64(res.ExitCode)},
		Labels:   map[string]string{"kernel": trim(res.Stdout)},
		Evidence: "uname -s",
	}, nil
}

// Describe renders the preflight plan.
func (p *Plugin) Describe(map[string]any, time.Duration) string {
	return "ssh key auth · sudo · snc binary dispatch · sha256 verify"
}

func trim(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r' || s[len(s)-1] == ' ') {
		s = s[:len(s)-1]
	}
	return s
}
