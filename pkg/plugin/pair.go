package plugin

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"strconv"
	"strings"
	"time"
)

// Pairwise plugin operations. The empty Operation on Request is the legacy
// node-local collect operation.
const (
	OperationCollect = "collect"
	OperationServer  = "server"
	OperationClient  = "client"
)

// ErrNotPairwise reports that a plugin is not a runner-orchestrated pairwise
// check; the runner falls back to the normal per-node collect path.
var ErrNotPairwise = errors.New("plugin is not pairwise")

// PairNode is the runner-supplied node view handed to a pairwise plugin.
type PairNode struct {
	Name      string            `json:"name"`
	Address   string            `json:"address"`
	IsControl bool              `json:"isControl,omitempty"`
	Nics      map[string]string `json:"nics,omitempty"`
}

// PairTest is one directed traffic test in a pair plan.
type PairTest struct {
	Index         int    `json:"index"`
	Total         int    `json:"total"`
	NIC           string `json:"nic"`
	Client        string `json:"client"`
	Server        string `json:"server"`
	ClientAddress string `json:"clientAddress"`
	ServerAddress string `json:"serverAddress"`
	Reverse       bool   `json:"reverse,omitempty"`
	Port          int    `json:"port,omitempty"`
	Streams       int    `json:"streams,omitempty"`
	DurationSec   int    `json:"durationSec,omitempty"`
	// BaselineMbps is the initiator NIC's negotiated speed (from ethtool on
	// the source node), supplied by the runner so reverse tests use the
	// server node's speed too. Zero with BaselineNote means the speed could
	// not be determined and the test should be SKIPped for later retest.
	BaselineMbps float64 `json:"baselineMbps,omitempty"`
	BaselineNote string  `json:"baselineNote,omitempty"`
	Command      string  `json:"command,omitempty"`
}

// Source returns the node that sends traffic for this test.
func (t PairTest) Source() string {
	if t.Reverse {
		return t.Server
	}
	return t.Client
}

// Target returns the node that receives traffic for this test.
func (t PairTest) Target() string {
	if t.Reverse {
		return t.Client
	}
	return t.Server
}

// Direction returns "forward" or "reverse".
func (t PairTest) Direction() string {
	if t.Reverse {
		return "reverse"
	}
	return "forward"
}

// PairResult is the measured outcome of one directed test.
type PairResult struct {
	NIC                string  `json:"nic"`
	From               string  `json:"from"`
	To                 string  `json:"to"`
	Reverse            bool    `json:"reverse,omitempty"`
	Client             string  `json:"client"`
	Server             string  `json:"server"`
	SumMbps            float64 `json:"sumMbps,omitempty"`
	BaselineMbps       float64 `json:"baselineMbps,omitempty"`
	UtilizationPercent float64 `json:"utilizationPercent,omitempty"`
	ThresholdPercent   float64 `json:"thresholdPercent,omitempty"`
	Verdict            Verdict `json:"verdict"`
	Note               string  `json:"note,omitempty"`
}

// PairPlan is the runner-orchestrated list of pairwise traffic tests.
type PairPlan struct {
	NICs             []string   `json:"nics"`
	Tests            []PairTest `json:"tests"`
	ThresholdPercent float64    `json:"thresholdPercent"`
	Port             int        `json:"port"`
	Streams          int        `json:"streams"`
	DurationSec      int        `json:"durationSec"`
}

// PairServerHandle controls a running pairwise server on one node.
type PairServerHandle interface {
	WaitReady(ctx context.Context) error
	Stop() error
}

// PairwiseExecutor is implemented by the control-side plugin adapter when the
// check is orchestrated centrally by the runner (for example iperf2).
type PairwiseExecutor interface {
	PlanPairwise(nodes []PairNode, options map[string]any, duration time.Duration) (PairPlan, error)
	StartPairServer(ctx context.Context, env *Env) (PairServerHandle, error)
	RunPairClient(ctx context.Context, env *Env, test PairTest) (Data, error)
}

// PairServerPlugin is implemented by a plugin binary that can run the shared
// server process for a pair plan ("snc-plugin-<name> server").
type PairServerPlugin interface {
	Serve(ctx context.Context, env *Env) error
}

// PairClientPlugin is implemented by a plugin binary that runs one directed
// client test ("snc-plugin-<name> client").
type PairClientPlugin interface {
	Client(ctx context.Context, env *Env, test PairTest) (Data, error)
}

// OptionString reads a string option, returning "" when unset.
func OptionString(options map[string]any, key string) string {
	v, ok := options[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case []byte:
		return strings.TrimSpace(string(t))
	default:
		return strings.TrimSpace(fmt.Sprint(t))
	}
}

// OptionInt reads an integer option; ok is false when the option is unset or
// not a valid integer. YAML decoding yields int while JSON yields float64.
func OptionInt(options map[string]any, key string) (int, bool, error) {
	v, ok := options[key]
	if !ok || v == nil {
		return 0, false, nil
	}
	switch t := v.(type) {
	case int:
		return t, true, nil
	case int64:
		return int(t), true, nil
	case float64:
		if math.Trunc(t) != t {
			return 0, true, fmt.Errorf("option %s must be an integer", key)
		}
		return int(t), true, nil
	case float32:
		if math.Trunc(float64(t)) != float64(t) {
			return 0, true, fmt.Errorf("option %s must be an integer", key)
		}
		return int(t), true, nil
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(t))
		if err != nil {
			return 0, true, fmt.Errorf("option %s must be an integer: %w", key, err)
		}
		return n, true, nil
	default:
		return 0, true, fmt.Errorf("option %s must be an integer", key)
	}
}

// OptionStrings reads a list-of-strings option.
func OptionStrings(options map[string]any, key string) ([]string, bool, error) {
	v, ok := options[key]
	if !ok || v == nil {
		return nil, false, nil
	}
	switch t := v.(type) {
	case []string:
		out := make([]string, 0, len(t))
		for _, s := range t {
			s = strings.TrimSpace(s)
			if s != "" {
				out = append(out, s)
			}
		}
		return out, true, nil
	case []any:
		out := make([]string, 0, len(t))
		for i, e := range t {
			s, ok := e.(string)
			if !ok {
				return nil, true, fmt.Errorf("option %s[%d] must be a string", key, i)
			}
			s = strings.TrimSpace(s)
			if s != "" {
				out = append(out, s)
			}
		}
		return out, true, nil
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return nil, true, nil
		}
		out := make([]string, 0, 2)
		for _, part := range strings.Split(s, ",") {
			part = strings.TrimSpace(part)
			if part != "" {
				out = append(out, part)
			}
		}
		return out, true, nil
	default:
		return nil, true, fmt.Errorf("option %s must be a list of strings", key)
	}
}

// OptionFloat reads a floating-point option.
func OptionFloat(options map[string]any, key string) (float64, bool, error) {
	v, ok := options[key]
	if !ok || v == nil {
		return 0, false, nil
	}
	switch t := v.(type) {
	case int:
		return float64(t), true, nil
	case int64:
		return float64(t), true, nil
	case float64:
		return t, true, nil
	case float32:
		return float64(t), true, nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		if err != nil {
			return 0, true, fmt.Errorf("option %s must be a number: %w", key, err)
		}
		return f, true, nil
	default:
		return 0, true, fmt.Errorf("option %s must be a number", key)
	}
}

// BuildFullMeshPlan builds the default full-mesh, serial pair plan:
// for every NIC (default eth0), every pair i<j in node order, forward then
// reverse. Nodes include the control node. A loopback / missing NIC address is
// rejected because the iperf server on another node could not be reached.
func BuildFullMeshPlan(nodes []PairNode, options map[string]any, duration time.Duration) (PairPlan, error) {
	plan := PairPlan{ThresholdPercent: 90, Port: 5001, Streams: 32}
	if len(nodes) < 2 {
		return plan, fmt.Errorf("iperf2 requires at least 2 nodes; got %d", len(nodes))
	}
	mode := OptionString(options, "mode")
	if mode != "" && mode != "full-mesh-serial" {
		return plan, fmt.Errorf("iperf2: unsupported mode %q (want full-mesh-serial)", mode)
	}
	var nics []string
	nicOne, hasNic := options["nic"]
	_, hasNics := options["nics"]
	if hasNic && hasNics {
		return plan, fmt.Errorf("iperf2: options nic and nics are mutually exclusive")
	}
	if hasNics {
		list, _, err := OptionStrings(options, "nics")
		if err != nil {
			return plan, fmt.Errorf("iperf2: %w", err)
		}
		nics = list
	} else if hasNic {
		s := OptionString(options, "nic")
		if s == "" {
			if ss, ok := nicOne.([]any); ok {
				list, _, err := OptionStrings(options, "nic")
				if err != nil {
					return plan, fmt.Errorf("iperf2: %w", err)
				}
				nics = list
				_ = ss
			}
		} else {
			nics = []string{s}
		}
	}
	if len(nics) == 0 {
		nics = []string{"eth0"}
	}
	seenNIC := map[string]bool{}
	for _, nic := range nics {
		if nic == "" {
			return plan, fmt.Errorf("iperf2: NIC name must not be empty")
		}
		if seenNIC[nic] {
			return plan, fmt.Errorf("iperf2: duplicate NIC %q", nic)
		}
		seenNIC[nic] = true
	}
	if port, ok, err := OptionInt(options, "port"); err != nil {
		return plan, fmt.Errorf("iperf2: %w", err)
	} else if ok {
		if port < 1 || port > 65535 {
			return plan, fmt.Errorf("iperf2: port %d out of range (1-65535)", port)
		}
		plan.Port = port
	}
	if streams, ok, err := OptionInt(options, "streams"); err != nil {
		return plan, fmt.Errorf("iperf2: %w", err)
	} else if ok {
		if streams < 1 {
			return plan, fmt.Errorf("iperf2: streams must be >= 1")
		}
		plan.Streams = streams
	}
	if p, ok, err := OptionFloat(options, "thresholdPercent"); err != nil {
		return plan, fmt.Errorf("iperf2: %w", err)
	} else if ok {
		if p <= 0 || p > 100 {
			return plan, fmt.Errorf("iperf2: thresholdPercent %.1f out of range (0-100]", p)
		}
		plan.ThresholdPercent = p
	}
	secs := int(math.Ceil(duration.Seconds()))
	if secs < 1 {
		secs = 1
	}
	plan.DurationSec = secs
	plan.NICs = nics
	plan.Tests = make([]PairTest, 0, len(nics)*len(nodes)*(len(nodes)-1))
	for _, nic := range nics {
		addr := make([]string, len(nodes))
		for i, n := range nodes {
			a := strings.TrimSpace(n.Nics[nic])
			if a == "" {
				if n.Address == "127.0.0.1" || n.Address == "::1" || n.Address == "localhost" {
					return plan, fmt.Errorf("iperf2: node %q has no address for NIC %s; configure a control node in nodes.yaml with a reachable address and nodes[].nics.%s (the auto-added control node at 127.0.0.1 cannot run pairwise traffic tests)", n.Name, nic, nic)
				}
				return plan, fmt.Errorf("iperf2: node %q has no address for NIC %s; configure nodes[].nics.%s", n.Name, nic, nic)
			}
			ip := net.ParseIP(a)
			if ip == nil {
				return plan, fmt.Errorf("iperf2: node %q NIC %s address %q is not a valid IP", n.Name, nic, a)
			}
			if ip.IsLoopback() || ip.IsUnspecified() {
				if n.IsControl {
					return plan, fmt.Errorf("iperf2: control node %q NIC %s address %q is loopback/unreachable; configure an explicit control node with a reachable address in nodes.yaml", n.Name, nic, a)
				}
				return plan, fmt.Errorf("iperf2: node %q NIC %s address %q is loopback/unreachable; iperf2 requires a reachable address on every node", n.Name, nic, a)
			}
			addr[i] = a
		}
		for i := 0; i < len(nodes); i++ {
			for j := i + 1; j < len(nodes); j++ {
				for _, rev := range []bool{false, true} {
					idx := len(plan.Tests) + 1
					t := PairTest{
						Index: idx, Total: len(nics) * len(nodes) * (len(nodes) - 1),
						NIC: nic, Client: nodes[i].Name, Server: nodes[j].Name,
						ClientAddress: addr[i], ServerAddress: addr[j],
						Reverse: rev, Port: plan.Port, Streams: plan.Streams, DurationSec: secs,
					}
					t.Command = clientCommand(t)
					plan.Tests = append(plan.Tests, t)
				}
			}
		}
	}
	for i := range plan.Tests {
		plan.Tests[i].Total = len(plan.Tests)
		plan.Tests[i].Index = i + 1
		plan.Tests[i].Command = clientCommand(plan.Tests[i])
	}
	return plan, nil
}

// ClientCommand renders the iperf2 client invocation for a test. The reverse
// (-R) direction still has the client on the client node; traffic flows from
// the server node to the client node.
func ClientCommand(t PairTest) string {
	return clientCommand(t)
}

func clientCommand(t PairTest) string {
	secs := t.DurationSec
	if secs < 1 {
		secs = 1
	}
	port := t.Port
	if port == 0 {
		port = 5001
	}
	streams := t.Streams
	if streams < 1 {
		streams = 32
	}
	var b strings.Builder
	fmt.Fprintf(&b, "iperf -c %s -B %s -i 1 -t %d -P %d -p %d -f m", t.ServerAddress, t.ClientAddress, secs, streams, port)
	if t.Reverse {
		b.WriteString(" -R")
	}
	return b.String()
}

// FindingsFromPairs converts non-PASS pair results into findings so the
// existing judging / reporting pipeline can aggregate them. A check with no
// non-PASS pairs therefore passes.
func FindingsFromPairs(pairs []PairResult) []Finding {
	findings := make([]Finding, 0)
	for _, p := range pairs {
		if p.Verdict == "" || p.Verdict == Pass {
			continue
		}
		threshold := p.ThresholdPercent
		if threshold == 0 {
			threshold = 90
		}
		msg := p.Note
		if msg == "" {
			msg = fmt.Sprintf("%s %s → %s (%s): %.2f%% of %.1f Mbps", p.NIC, p.From, p.To, direction(p.Reverse), p.UtilizationPercent, p.BaselineMbps)
		}
		findings = append(findings, Finding{
			Metric: "iperf2_pair", Actual: p.UtilizationPercent, ActualOK: p.BaselineMbps > 0,
			Expected: fmt.Sprintf(">= %.0f%% of negotiated link speed", threshold),
			Verdict:  p.Verdict, Message: msg,
		})
	}
	return findings
}

func direction(reverse bool) string {
	if reverse {
		return "reverse"
	}
	return "forward"
}
