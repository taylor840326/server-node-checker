package node

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// SSHDefaults is the `ssh:` block of nodes.yaml.
type SSHDefaults struct {
	User          string `yaml:"user"`
	Port          int    `yaml:"port"`
	Key           string `yaml:"key"`
	Timeout       string `yaml:"timeout"`
	HostKeyPolicy string `yaml:"hostKeyPolicy"`
}

// Entry is one node in nodes.yaml.
type Entry struct {
	Name    string            `yaml:"name"`
	Address string            `yaml:"address"`
	Role    string            `yaml:"role"`
	User    string            `yaml:"user"`
	Port    int               `yaml:"port"`
	Key     string            `yaml:"key"`
	Labels  map[string]string `yaml:"labels"`
	RDMA    []string          `yaml:"rdmaDevices"`
	Nics    map[string]string `yaml:"nics"`
}

// Config is the parsed nodes.yaml document.
type Config struct {
	APIVersion string      `yaml:"apiVersion"`
	Kind       string      `yaml:"kind"`
	SSH        SSHDefaults `yaml:"ssh"`
	Nodes      []Entry     `yaml:"nodes"`
}

// FlagOverrides are the --ssh-* command-line flags; zero values mean unset.
type FlagOverrides struct {
	User          string
	Port          int
	Key           string
	Timeout       time.Duration
	HostKeyPolicy string
}

// DialConfig is everything needed to dial one remote worker.
type DialConfig struct {
	Host           string
	Port           int
	User           string
	Key            string
	Timeout        time.Duration
	HostKeyPolicy  string // accept-new | strict
	KnownHostsPath string
}

// ParseConfig parses nodes.yaml strictly (unknown fields rejected).
func ParseConfig(data []byte, path string) (*Config, error) {
	var c Config
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("node config %s: %w", path, err)
	}
	if c.APIVersion != "" && c.APIVersion != "snc/v1" {
		return nil, fmt.Errorf("node config %s: unsupported apiVersion %q (want snc/v1)", path, c.APIVersion)
	}
	if c.Kind != "" && c.Kind != "NodeConfig" {
		return nil, fmt.Errorf("node config %s: unexpected kind %q (want NodeConfig)", path, c.Kind)
	}
	if len(c.Nodes) == 0 {
		return nil, fmt.Errorf("node config %s: nodes list is empty", path)
	}
	seen := map[string]bool{}
	for i, e := range c.Nodes {
		if e.Address == "" {
			return nil, fmt.Errorf("node config %s: nodes[%d]: address is required", path, i)
		}
		name := e.Name
		if name == "" {
			name = e.Address
		}
		if seen[name] {
			return nil, fmt.Errorf("node config %s: duplicate node name %q", path, name)
		}
		seen[name] = true
		switch e.Role {
		case "", "control", "worker":
		default:
			return nil, fmt.Errorf("node config %s: nodes[%d]: unknown role %q (want control|worker)", path, i, e.Role)
		}
		if e.Port != 0 && (e.Port < 1 || e.Port > 65535) {
			return nil, fmt.Errorf("node config %s: nodes[%d]: port %d out of range", path, i, e.Port)
		}
		for nic, addr := range e.Nics {
			if strings.TrimSpace(nic) == "" {
				return nil, fmt.Errorf("node config %s: nodes[%d]: nics: NIC name must not be empty", path, i)
			}
			okAddr := net.ParseIP(strings.TrimSpace(addr)) != nil
			if !okAddr && strings.Contains(addr, "/") {
				if _, _, err := net.ParseCIDR(strings.TrimSpace(addr)); err == nil {
					okAddr = true
				}
			}
			if !okAddr {
				return nil, fmt.Errorf("node config %s: nodes[%d]: nics[%s]: address %q is not a valid IP or IP/CIDR", path, i, nic, addr)
			}
		}
	}
	if c.SSH.Port != 0 && (c.SSH.Port < 1 || c.SSH.Port > 65535) {
		return nil, fmt.Errorf("node config %s: ssh.port %d out of range", path, c.SSH.Port)
	}
	if c.SSH.Timeout != "" {
		if _, err := time.ParseDuration(c.SSH.Timeout); err != nil {
			return nil, fmt.Errorf("node config %s: ssh.timeout: %w", path, err)
		}
	}
	switch c.SSH.HostKeyPolicy {
	case "", "accept-new", "strict":
	default:
		return nil, fmt.Errorf("node config %s: ssh.hostKeyPolicy %q (want accept-new|strict)", path, c.SSH.HostKeyPolicy)
	}
	return &c, nil
}

func currentUser() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		// strip domain on Windows-style usernames
		if i := strings.LastIndexAny(u.Username, "\\/"); i >= 0 {
			return u.Username[i+1:]
		}
		return u.Username
	}
	return os.Getenv("USER")
}

func expandHome(p string) string {
	if p == "" || p == "~" {
		if p == "" {
			return ""
		}
	}
	if strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, p[2:])
		}
	}
	return p
}

// DefaultKeyPath resolves the private key: explicit path, ~/.ssh/id_ed25519,
// ~/.ssh/id_rsa; empty means "try ssh-agent".
func DefaultKeyPath(explicit string) string {
	if explicit != "" {
		return expandHome(explicit)
	}
	if h, err := os.UserHomeDir(); err == nil {
		for _, name := range []string{"id_ed25519", "id_rsa"} {
			p := filepath.Join(h, ".ssh", name)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	return ""
}

// Resolve converts nodes.yaml + flags into resolved nodes and dial configs.
// A control node entry runs locally; if the config marks none as control, the
// current host is appended as control (D-24 / cli-reference §9).
func Resolve(cfg *Config, flags FlagOverrides, hostname string) ([]Node, []DialConfig, error) {
	if hostname == "" {
		hostname, _ = os.Hostname()
	}
	if hostname == "" {
		hostname = "localhost"
	}
	if flags.HostKeyPolicy != "" && flags.HostKeyPolicy != "accept-new" && flags.HostKeyPolicy != "strict" {
		return nil, nil, fmt.Errorf("invalid --ssh-host-key-policy %q (want accept-new|strict)", flags.HostKeyPolicy)
	}
	if flags.Port != 0 && (flags.Port < 1 || flags.Port > 65535) {
		return nil, nil, fmt.Errorf("invalid --ssh-port %d", flags.Port)
	}
	sshUser := flags.User
	if sshUser == "" {
		sshUser = cfg.SSH.User
	}
	if sshUser == "" {
		sshUser = currentUser()
	}
	sshPort := flags.Port
	if sshPort == 0 {
		sshPort = cfg.SSH.Port
	}
	if sshPort == 0 {
		sshPort = 22
	}
	sshTimeout := flags.Timeout
	if sshTimeout == 0 {
		if cfg.SSH.Timeout != "" {
			d, err := time.ParseDuration(cfg.SSH.Timeout)
			if err != nil {
				return nil, nil, err
			}
			sshTimeout = d
		} else {
			sshTimeout = 10 * time.Second
		}
	}
	policy := flags.HostKeyPolicy
	if policy == "" {
		policy = cfg.SSH.HostKeyPolicy
	}
	if policy == "" {
		policy = "accept-new"
	}
	keyDefault := flags.Key
	if keyDefault == "" {
		keyDefault = cfg.SSH.Key
	}

	var nodes []Node
	var dials []DialConfig
	hasControl := false
	for _, e := range cfg.Nodes {
		name := e.Name
		if name == "" {
			name = e.Address
		}
		u := e.User
		if u == "" {
			u = sshUser
		}
		p := e.Port
		if p == 0 {
			p = sshPort
		}
		k := e.Key
		if k == "" {
			k = keyDefault
		}
		role := Role(e.Role)
		if role == "" {
			role = RoleWorker
		}
		if role == RoleControl {
			hasControl = true
		}
		n := Node{Name: name, Address: e.Address, Role: role, User: u, Port: p, Key: k, Labels: e.Labels, RDMA: e.RDMA, Nics: e.Nics}
		nodes = append(nodes, n)
		dials = append(dials, DialConfig{
			Host: e.Address, Port: p, User: u,
			Key: DefaultKeyPath(k), Timeout: sshTimeout,
			HostKeyPolicy: policy, KnownHostsPath: expandHome("~/.ssh/known_hosts"),
		})
	}
	if !hasControl {
		nodes = append([]Node{{Name: hostname, Address: "127.0.0.1", Role: RoleControl}}, nodes...)
		dials = append([]DialConfig{{}}, dials...)
	}
	if len(nodes) == 0 {
		return nil, nil, errors.New("no nodes resolved")
	}
	return nodes, dials, nil
}

// LocalControl returns the single-node default set (control node only).
func LocalControl(hostname string) (Node, DialConfig) {
	if hostname == "" {
		hostname, _ = os.Hostname()
	}
	if hostname == "" {
		hostname = "localhost"
	}
	n := Node{Name: hostname, Address: "127.0.0.1", Role: RoleControl}
	return n, DialConfig{}
}

// FormatPort returns port as string (helper for logs).
func FormatPort(p int) string { return strconv.Itoa(p) }
