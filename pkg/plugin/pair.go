package plugin

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"reflect"
	"sort"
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
	Name      string `json:"name"`
	Address   string `json:"address"`
	IsControl bool   `json:"isControl,omitempty"`
}

// PairTest is one directed traffic test in a pair plan.
type PairTest struct {
	Index int `json:"index"`
	Total int `json:"total"`
	// NIC is the initiator (source) NIC, used for baseline lookup.
	NIC           string `json:"nic"`
	ClientNIC     string `json:"clientNIC,omitempty"`
	ServerNIC     string `json:"serverNIC,omitempty"`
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
	ClientNIC          string  `json:"clientNIC,omitempty"`
	ServerNIC          string  `json:"serverNIC,omitempty"`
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
	PairMode         string     `json:"pairMode,omitempty"`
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

// nicAddress is one parsed options.nics.<node>.<nic> value (IP or IP/prefix).
type nicAddress struct {
	raw    string
	ip     string
	ipNet  *net.IPNet
	prefix string
}

// parseNICAddress accepts IP, IP/prefix (IPv4 or IPv6). When the prefix is
// omitted it defaults to /24 for IPv4 (per documented contract) and /64 for
// IPv6.
func parseNICAddress(raw string) (nicAddress, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nicAddress{}, fmt.Errorf("empty address")
	}
	if strings.Contains(raw, "/") {
		ip, ipnet, err := net.ParseCIDR(raw)
		if err != nil {
			return nicAddress{}, fmt.Errorf("address %q is not a valid IP/CIDR: %w", raw, err)
		}
		return nicAddress{raw: raw, ip: ip.String(), ipNet: ipnet, prefix: raw}, nil
	}
	ip := net.ParseIP(raw)
	if ip == nil {
		return nicAddress{}, fmt.Errorf("address %q is not a valid IP", raw)
	}
	bits := 128
	prefix := 64
	if ip.To4() != nil {
		bits = 32
		prefix = 24
	}
	ipnet := &net.IPNet{IP: ip.Mask(net.CIDRMask(prefix, bits)), Mask: net.CIDRMask(prefix, bits)}
	return nicAddress{raw: raw, ip: ip.String(), ipNet: ipnet, prefix: raw + fmt.Sprintf("/%d", prefix)}, nil
}

func (a nicAddress) isLoopbackOrUnspecified() bool {
	ip := net.ParseIP(a.ip)
	return ip == nil || ip.IsLoopback() || ip.IsUnspecified()
}

func sameSubnet(a, b nicAddress) bool {
	if a.ipNet == nil || b.ipNet == nil {
		return false
	}
	return a.ipNet.String() == b.ipNet.String()
}

// NormalizeNICName returns the kernel-facing name used for ethtool probes:
// veth peer suffixes such as "eth0@if7" become "eth0"; bond/VLAN names are
// kept as entered (VLAN parent fallback is handled by ProbeEthtoolSpeed).
func NormalizeNICName(nic string) string {
	nic = strings.TrimSpace(nic)
	if i := strings.Index(nic, "@"); i >= 0 {
		return nic[:i]
	}
	return nic
}

func parsePositiveFloat(v any, key string) (float64, error) {
	switch t := v.(type) {
	case int:
		if t <= 0 {
			return 0, fmt.Errorf("%s must be > 0", key)
		}
		return float64(t), nil
	case int64:
		if t <= 0 {
			return 0, fmt.Errorf("%s must be > 0", key)
		}
		return float64(t), nil
	case float64:
		if t <= 0 || math.IsNaN(t) || math.IsInf(t, 0) {
			return 0, fmt.Errorf("%s must be > 0", key)
		}
		return t, nil
	case float32:
		return parsePositiveFloat(float64(t), key)
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		if err != nil || f <= 0 || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, fmt.Errorf("%s must be a positive number", key)
		}
		return f, nil
	default:
		return 0, fmt.Errorf("%s must be a positive number", key)
	}
}

// BaselineOverride reads the optional baselineMbps option. It accepts either
// one positive number (applies to every NIC, useful with --check-param) or a
// map of NIC name -> positive number (YAML/JSON scenario options). Lookup
// tries the exact name first, then the normalized runtime name.
func BaselineOverride(options map[string]any, nic string) (float64, bool, error) {
	v, ok := options["baselineMbps"]
	if !ok || v == nil {
		return 0, false, nil
	}
	switch m := v.(type) {
	case map[string]any:
		for _, key := range []string{nic, NormalizeNICName(nic)} {
			if key == "" {
				continue
			}
			if val, found := m[key]; found {
				f, err := parsePositiveFloat(val, "baselineMbps"+key)
				if err != nil {
					return 0, true, err
				}
				return f, true, nil
			}
		}
		for key, val := range m {
			if NormalizeNICName(key) == NormalizeNICName(nic) {
				f, err := parsePositiveFloat(val, "baselineMbps"+key)
				if err != nil {
					return 0, true, err
				}
				return f, true, nil
			}
		}
		return 0, false, nil
	case map[string]string:
		anymap := make(map[string]any, len(m))
		for k, val := range m {
			anymap[k] = val
		}
		return BaselineOverride(map[string]any{"baselineMbps": anymap}, nic)
	default:
		f, err := parsePositiveFloat(v, "baselineMbps")
		if err != nil {
			return 0, true, err
		}
		return f, true, nil
	}
}

func validateBaselineOption(options map[string]any) error {
	v, ok := options["baselineMbps"]
	if !ok || v == nil {
		return nil
	}
	switch m := v.(type) {
	case map[string]any:
		for k, val := range m {
			if _, err := parsePositiveFloat(val, "baselineMbps."+k); err != nil {
				return err
			}
		}
		return nil
	case map[string]string:
		for k, val := range m {
			if _, err := parsePositiveFloat(val, "baselineMbps."+k); err != nil {
				return err
			}
		}
		return nil
	default:
		_, err := parsePositiveFloat(v, "baselineMbps")
		return err
	}
}

func toStringMap(v any) (map[string]any, bool) {
	if v == nil {
		return nil, false
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Map || rv.Type().Key().Kind() != reflect.String {
		return nil, false
	}
	out := make(map[string]any, rv.Len())
	iter := rv.MapRange()
	for iter.Next() {
		out[iter.Key().String()] = iter.Value().Interface()
	}
	return out, true
}

// parsePlanNICs reads options.nics in the node -> NIC -> address shape.
// Every configured node must have at least one NIC address; unknown node
// names and the removed flat list/string forms are rejected.
func parsePlanNICs(nodes []PairNode, options map[string]any) (map[string]map[string]nicAddress, error) {
	if _, ok := options["nic"]; ok {
		return nil, fmt.Errorf("iperf2: option nic is deprecated and no longer supported; configure options.nics.<node>.<nic> instead")
	}
	raw, ok := options["nics"]
	if !ok || raw == nil {
		return nil, fmt.Errorf("iperf2: options.nics is required (node name -> NIC name -> address)")
	}
	top, ok := toStringMap(raw)
	if !ok {
		return nil, fmt.Errorf("iperf2: options.nics must be a map of node name -> NIC name -> address; list/string forms are no longer supported")
	}
	known := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		known[n.Name] = true
	}
	for name := range top {
		if !known[name] {
			return nil, fmt.Errorf("iperf2: options.nics references unknown node %q", name)
		}
	}
	out := make(map[string]map[string]nicAddress, len(nodes))
	for _, n := range nodes {
		entry, ok := top[n.Name]
		if !ok || entry == nil {
			if n.IsControl && (n.Address == "127.0.0.1" || n.Address == "::1" || n.Address == "localhost") {
				return nil, fmt.Errorf("iperf2: options.nics is missing node %q; configure an explicit control node in nodes.yaml with a reachable address and configure options.nics.%s.<nic> (the auto-added control node at 127.0.0.1 cannot run pairwise traffic tests)", n.Name, n.Name)
			}
			return nil, fmt.Errorf("iperf2: options.nics is missing node %q; configure options.nics.%s.<nic>", n.Name, n.Name)
		}
		m, ok := toStringMap(entry)
		if !ok {
			return nil, fmt.Errorf("iperf2: options.nics.%s must be a map of NIC name -> address", n.Name)
		}
		if len(m) == 0 {
			return nil, fmt.Errorf("iperf2: options.nics.%s must configure at least one NIC", n.Name)
		}
		parsed := make(map[string]nicAddress, len(m))
		for nic, v := range m {
			nic = strings.TrimSpace(nic)
			if nic == "" {
				return nil, fmt.Errorf("iperf2: options.nics.%s: NIC name must not be empty", n.Name)
			}
			rawAddr, ok := v.(string)
			if !ok {
				return nil, fmt.Errorf("iperf2: options.nics.%s.%s must be an IP or IP/prefix string", n.Name, nic)
			}
			rawAddr = strings.TrimSpace(rawAddr)
			if rawAddr == "" {
				return nil, fmt.Errorf("iperf2: options.nics.%s.%s: address must not be empty", n.Name, nic)
			}
			a, err := parseNICAddress(rawAddr)
			if err != nil {
				return nil, fmt.Errorf("iperf2: options.nics.%s.%s: %v", n.Name, nic, err)
			}
			if _, dup := parsed[nic]; dup {
				return nil, fmt.Errorf("iperf2: options.nics.%s: duplicate NIC %q", n.Name, nic)
			}
			parsed[nic] = a
		}
		out[n.Name] = parsed
	}
	return out, nil
}

// BuildFullMeshPlan builds the serial pair plan. pairMode same-device (the
// default) pairs nodes on the same NIC name in the same subnet; pairMode
// cross-device enumerates pairs of differently named NICs whose subnets
// differ. Every pair is tested forward then reverse. Nodes include the
// control node. A loopback / missing NIC address is rejected because the
// iperf server on another node could not be reached.
func BuildFullMeshPlan(nodes []PairNode, options map[string]any, duration time.Duration) (PairPlan, error) {
	plan := PairPlan{ThresholdPercent: 90, Port: 5001, Streams: 32, PairMode: "same-device"}
	if len(nodes) < 2 {
		return plan, fmt.Errorf("iperf2 requires at least 2 nodes; got %d", len(nodes))
	}
	mode := OptionString(options, "mode")
	if mode != "" && mode != "full-mesh-serial" {
		return plan, fmt.Errorf("iperf2: unsupported mode %q (want full-mesh-serial)", mode)
	}
	pairMode := strings.TrimSpace(OptionString(options, "pairMode"))
	switch pairMode {
	case "", "same-device":
		pairMode = "same-device"
	case "cross-device":
	default:
		return plan, fmt.Errorf("iperf2: unsupported pairMode %q (want same-device|cross-device)", pairMode)
	}
	plan.PairMode = pairMode
	if err := validateBaselineOption(options); err != nil {
		return plan, fmt.Errorf("iperf2: %w", err)
	}
	nicsByNode, err := parsePlanNICs(nodes, options)
	if err != nil {
		return plan, err
	}
	var selected []string
	if pairMode == "same-device" {
		nicSet := map[string]bool{}
		for _, n := range nodes {
			for nic := range nicsByNode[n.Name] {
				nicSet[nic] = true
			}
		}
		for nic := range nicSet {
			selected = append(selected, nic)
		}
		sort.Strings(selected)
		for _, nic := range selected {
			for _, n := range nodes {
				if _, ok := nicsByNode[n.Name][nic]; !ok {
					return plan, fmt.Errorf("iperf2: options.nics: node %q has no address for NIC %s (same-device requires the same NIC names on every node; configure options.nics.%s.%s or use pairMode=cross-device)", n.Name, nic, n.Name, nic)
				}
			}
		}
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

	lookupAddr := func(n PairNode, nic string) (nicAddress, error) {
		a, ok := nicsByNode[n.Name][nic]
		if !ok {
			return nicAddress{}, fmt.Errorf("iperf2: options.nics.%s is missing NIC %s", n.Name, nic)
		}
		if a.isLoopbackOrUnspecified() {
			if n.IsControl {
				return nicAddress{}, fmt.Errorf("iperf2: control node %q NIC %s address %q is loopback/unreachable; configure an explicit control node with a reachable address in nodes.yaml and options.nics.%s.%s", n.Name, nic, a.raw, n.Name, nic)
			}
			return nicAddress{}, fmt.Errorf("iperf2: node %q NIC %s address %q is loopback/unreachable; iperf2 requires a reachable address on every node", n.Name, nic, a.raw)
		}
		return a, nil
	}

	if pairMode == "same-device" {
		plan.NICs = selected
		for _, nic := range selected {
			addrs := make([]nicAddress, len(nodes))
			for i, n := range nodes {
				a, aerr := lookupAddr(n, nic)
				if aerr != nil {
					return plan, aerr
				}
				addrs[i] = a
			}
			for i := 0; i < len(nodes); i++ {
				for j := i + 1; j < len(nodes); j++ {
					if !sameSubnet(addrs[i], addrs[j]) {
						return plan, fmt.Errorf("iperf2: pairMode=same-device: NIC %s on %q (%s) and %q (%s) are not in the same subnet; configure matching IP/prefix or use pairMode=cross-device for different NICs/subnets", nic, nodes[i].Name, addrs[i].prefix, nodes[j].Name, addrs[j].prefix)
					}
					for _, rev := range []bool{false, true} {
						t := PairTest{
							NIC: nic, ClientNIC: nic, ServerNIC: nic,
							Client: nodes[i].Name, Server: nodes[j].Name,
							ClientAddress: addrs[i].ip, ServerAddress: addrs[j].ip,
							Reverse: rev, Port: plan.Port, Streams: plan.Streams, DurationSec: secs,
						}
						t.Command = clientCommand(t)
						plan.Tests = append(plan.Tests, t)
					}
				}
			}
		}
	} else {
		// cross-device: each node contributes the NICs configured for it in
		// options.nics.<node>. Only combinations with different NIC names and
		// different subnets are paired.
		nodeNICs := make([][]string, len(nodes))
		nodeAddrs := make([]map[string]nicAddress, len(nodes))
		usedNICs := map[string]bool{}
		for i, n := range nodes {
			var names []string
			for name := range nicsByNode[n.Name] {
				names = append(names, name)
			}
			sort.Strings(names)
			nodeNICs[i] = names
			nodeAddrs[i] = map[string]nicAddress{}
			for _, nic := range names {
				a, aerr := lookupAddr(n, nic)
				if aerr != nil {
					return plan, aerr
				}
				nodeAddrs[i][nic] = a
			}
		}
		for i := 0; i < len(nodes); i++ {
			for j := i + 1; j < len(nodes); j++ {
				for _, nicA := range nodeNICs[i] {
					for _, nicB := range nodeNICs[j] {
						if nicA == nicB {
							continue
						}
						a := nodeAddrs[i][nicA]
						b := nodeAddrs[j][nicB]
						if sameSubnet(a, b) {
							continue
						}
						usedNICs[nicA] = true
						usedNICs[nicB] = true
						for _, rev := range []bool{false, true} {
							sourceNIC := nicA
							if rev {
								sourceNIC = nicB
							}
							t := PairTest{
								NIC: sourceNIC, ClientNIC: nicA, ServerNIC: nicB,
								Client: nodes[i].Name, Server: nodes[j].Name,
								ClientAddress: a.ip, ServerAddress: b.ip,
								Reverse: rev, Port: plan.Port, Streams: plan.Streams, DurationSec: secs,
							}
							t.Command = clientCommand(t)
							plan.Tests = append(plan.Tests, t)
						}
					}
				}
			}
		}
		if len(plan.Tests) == 0 {
			return plan, fmt.Errorf("iperf2: pairMode=cross-device: no NIC pairs found with different NIC names and different subnets across nodes")
		}
		for name := range usedNICs {
			plan.NICs = append(plan.NICs, name)
		}
		for x := 1; x < len(plan.NICs); x++ {
			for y := x; y > 0 && plan.NICs[y] < plan.NICs[y-1]; y-- {
				plan.NICs[y], plan.NICs[y-1] = plan.NICs[y-1], plan.NICs[y]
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
			label := p.NIC
			if p.ClientNIC != "" && p.ServerNIC != "" && p.ClientNIC != p.ServerNIC {
				label = p.ClientNIC + "→" + p.ServerNIC
			}
			msg = fmt.Sprintf("%s %s → %s (%s): %.2f%% of %.1f Mbps", label, p.From, p.To, direction(p.Reverse), p.UtilizationPercent, p.BaselineMbps)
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
