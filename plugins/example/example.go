// Package example is a template plugin with no external dependencies. It
// demonstrates the plugin contract (Descriptor/Collect/Analyze/Judge).
package example

import (
	"context"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/criteria"
	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
)

// Descriptor is the static metadata of the example plugin.
var Descriptor = plugin.Descriptor{
	Name:        "example",
	Category:    "example",
	Version:     "1.0.0",
	Description: "Example plugin template (no external dependencies)",
	Checks:      []string{"example"},
	Order:       900,
}

// Plugin is the example plugin.
type Plugin struct {
	plugin.Base
}

// New returns a new example plugin instance.
func New() plugin.Plugin { return &Plugin{Base: plugin.Base{Desc: Descriptor}} }

func init() { plugin.Register(New) }

// Collect runs `uname -s` and reports its exit code.
func (p *Plugin) Collect(ctx context.Context, env *plugin.Env) (plugin.Data, error) {
	res, err := env.Exec.Run(ctx, []string{"uname", "-s"}, node.RunOptions{})
	if err != nil {
		return plugin.Data{}, err
	}
	return plugin.Data{
		Metrics:  map[string]float64{"exit_code": float64(res.ExitCode)},
		Evidence: "uname -s",
	}, nil
}

// Describe renders the planned command.
func (p *Plugin) Describe(map[string]any, time.Duration) string { return "uname -s" }

// DefaultCriteria returns the plugin's built-in rules.
func (p *Plugin) DefaultCriteria() criteria.Criteria {
	return criteria.Criteria{
		APIVersion: "snc/v1", Kind: "Criteria",
		Spec: criteria.CriteriaSpec{Checks: map[string]criteria.CheckCriteria{
			"example": {Missing: criteria.MissingError, Rules: []criteria.Rule{
				{Metric: "exit_code", Op: "==", Value: f(0), Severity: criteria.SeverityFail, Source: "plugin"},
			}},
		}},
	}
}

func f(v float64) *float64 { return &v }
