package runner

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/taylor840326/server-node-checker/pkg/plugin"
)

// consistencyResult is the outcome of evaluating the Consistency rules
// reported by a plugin for one check across all nodes.
type consistencyResult struct {
	findings     []plugin.Finding
	nodeMessages map[string]string
}

// evaluateConsistency checks each rule's per-node metric across nodes. It
// emits one PASS finding when all reporting nodes agree, one SKIP finding
// when fewer than two nodes report the metric, and WARN findings for the
// inconsistent node(s) otherwise. On a unique majority only minority nodes
// are warned; on a tie all reporting nodes are warned. nodeMessages carries
// the unprefixed message for each warned node so the runner can downgrade
// that node's verdict/message.
func evaluateConsistency(rules []plugin.ConsistencyRule, outcomes map[string]*nodeOutcome, names []string) consistencyResult {
	res := consistencyResult{nodeMessages: map[string]string{}}
	if len(rules) == 0 {
		return res
	}
	type valueGroup struct {
		value float64
		nodes []string
	}
	for _, rule := range rules {
		if rule.Metric == "" {
			continue
		}
		label := strings.TrimSpace(rule.Label)
		if label == "" {
			label = rule.Metric
		}
		findingMetric := rule.Metric + "_consistency"
		// Collect the metric reported by each successfully collected node.
		vals := map[string]float64{}
		groupsByKey := map[string]*valueGroup{}
		keys := []string{}
		reported := []string{}
		for _, name := range names {
			o := outcomes[name]
			if o == nil || o.errorMsg != "" {
				continue
			}
			v, ok := o.metrics[rule.Metric]
			if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}
			reported = append(reported, name)
			vals[name] = v
			key := strconv.FormatFloat(math.Round(v*1e6)/1e6, 'f', -1, 64)
			g, ok := groupsByKey[key]
			if !ok {
				g = &valueGroup{value: v}
				groupsByKey[key] = g
				keys = append(keys, key)
			}
			g.nodes = append(g.nodes, name)
		}
		if len(reported) < 2 {
			res.findings = append(res.findings, plugin.Finding{
				Metric: findingMetric, Expected: ">= 2 nodes reporting " + rule.Metric,
				Verdict: plugin.Skip,
				Message: fmt.Sprintf("%s consistency skipped: requires at least 2 nodes reporting %s (got %d)", label, rule.Metric, len(reported)),
			})
			continue
		}
		groups := make([]*valueGroup, 0, len(groupsByKey))
		for _, k := range keys {
			groups = append(groups, groupsByKey[k])
		}
		sort.Slice(groups, func(i, j int) bool { return groups[i].value < groups[j].value })
		summaryParts := make([]string, 0, len(reported))
		for _, name := range reported {
			summaryParts = append(summaryParts, fmt.Sprintf("%s=%s", name, formatConsistencyValue(vals[name])))
		}
		summary := strings.Join(summaryParts, ", ")
		if len(groups) == 1 {
			g := groups[0]
			res.findings = append(res.findings, plugin.Finding{
				Metric: findingMetric, Actual: g.value, ActualOK: true,
				Expected: fmt.Sprintf("same %s on all nodes", label),
				Verdict:  plugin.Pass,
				Message:  fmt.Sprintf("%s consistent across %d nodes: %s (%s)", label, len(reported), formatConsistencyValue(g.value), summary),
			})
			continue
		}
		// Find a unique most-common value. If the highest frequency is shared
		// by two or more values, there is no majority and every node is warned.
		maxFreq := 0
		modeCount := 0
		modeIdx := -1
		for i, g := range groups {
			n := len(g.nodes)
			if n > maxFreq {
				maxFreq, modeIdx, modeCount = n, i, 1
			} else if n == maxFreq {
				modeCount++
			}
		}
		hasMajority := modeCount == 1
		modeValue := 0.0
		expected := fmt.Sprintf("same %s on all nodes", label)
		if hasMajority {
			modeValue = groups[modeIdx].value
			expected = fmt.Sprintf("same %s on all nodes (majority %s)", label, formatConsistencyValue(modeValue))
		}
		for _, name := range reported {
			v := vals[name]
			if hasMajority && math.Abs(v-modeValue) <= 1e-6 {
				continue
			}
			var msg string
			if hasMajority {
				msg = fmt.Sprintf("%s mismatch: this node reports %s, majority reports %s (%s)", label, formatConsistencyValue(v), formatConsistencyValue(modeValue), summary)
			} else {
				msg = fmt.Sprintf("%s mismatch: this node reports %s; no majority (%s)", label, formatConsistencyValue(v), summary)
			}
			res.findings = append(res.findings, plugin.Finding{
				Metric: findingMetric, Actual: v, ActualOK: true,
				Expected: expected, Verdict: plugin.Warn,
				Message: "[" + name + "] " + msg,
			})
			res.nodeMessages[name] = msg
		}
	}
	return res
}

func formatConsistencyValue(v float64) string {
	return strconv.FormatFloat(math.Round(v*1e6)/1e6, 'f', -1, 64)
}

// collectConsistencyRules gathers the rules reported by nodes for a check,
// preserving first-seen order and removing duplicates by metric name.
func collectConsistencyRules(outcomes map[string]*nodeOutcome, names []string) []plugin.ConsistencyRule {
	var rules []plugin.ConsistencyRule
	seen := map[string]bool{}
	for _, name := range names {
		o := outcomes[name]
		if o == nil {
			continue
		}
		for _, rule := range o.consistency {
			if rule.Metric == "" || seen[rule.Metric] {
				continue
			}
			seen[rule.Metric] = true
			rules = append(rules, rule)
		}
	}
	return rules
}
