package node

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const validNodes = `
apiVersion: snc/v1
kind: NodeConfig
ssh:
  user: tester
  port: 2222
  timeout: 5s
  hostKeyPolicy: strict
nodes:
  - name: ctrl
    address: 10.0.0.1
    role: control
  - name: w1
    address: 10.0.0.2
    user: worker1
    port: 22
    labels: { rack: a1 }
`

func TestParseConfigValid(t *testing.T) {
	cfg, err := ParseConfig([]byte(validNodes), "nodes.yaml")
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	if len(cfg.Nodes) != 2 || cfg.SSH.User != "tester" || cfg.SSH.Port != 2222 {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestParseConfigInvalid(t *testing.T) {
	cases := map[string]string{
		"unknown field":  strings.Replace(validNodes, "kind: NodeConfig", "kind: NodeConfig\nbogus: 1", 1),
		"bad apiVersion": strings.Replace(validNodes, "apiVersion: snc/v1", "apiVersion: v2", 1),
		"bad kind":       strings.Replace(validNodes, "kind: NodeConfig", "kind: Other", 1),
		"no nodes":       "apiVersion: snc/v1\nkind: NodeConfig\nnodes: []\n",
		"no address": strings.Replace(validNodes,
			"  - name: w1\n    address: 10.0.0.2", "  - name: w1", 1),
		"duplicate": strings.Replace(validNodes,
			"  - name: w1\n    address: 10.0.0.2", "  - name: ctrl\n    address: 10.0.0.2", 1),
		"bad role":        strings.Replace(validNodes, "role: control", "role: boss", 1),
		"port range":      strings.Replace(validNodes, "port: 22", "port: 70000", 1),
		"bad timeout":     strings.Replace(validNodes, "timeout: 5s", "timeout: soon", 1),
		"bad host policy": strings.Replace(validNodes, "hostKeyPolicy: strict", "hostKeyPolicy: yolo", 1),
	}
	for name, doc := range cases {
		if _, err := ParseConfig([]byte(doc), "nodes.yaml"); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestResolve(t *testing.T) {
	cfg, err := ParseConfig([]byte(validNodes), "nodes.yaml")
	if err != nil {
		t.Fatal(err)
	}
	nodes, dials, err := Resolve(cfg, FlagOverrides{}, "myhost")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(nodes) != 2 || len(dials) != 2 {
		t.Fatalf("nodes=%d dials=%d", len(nodes), len(dials))
	}
	if nodes[0].Role != RoleControl || nodes[0].Address != "10.0.0.1" {
		t.Errorf("control node = %+v", nodes[0])
	}
	// Inherits ssh defaults.
	if dials[0].User != "tester" || dials[0].Port != 2222 || dials[0].HostKeyPolicy != "strict" || dials[0].Timeout != 5*time.Second {
		t.Errorf("dial defaults = %+v", dials[0])
	}
	// Per-node overrides.
	if nodes[1].User != "worker1" || nodes[1].Port != 22 {
		t.Errorf("worker = %+v", nodes[1])
	}
	if nodes[1].Labels["rack"] != "a1" {
		t.Errorf("labels = %v", nodes[1].Labels)
	}

	// Flags override config defaults.
	nodes, dials, err = Resolve(cfg, FlagOverrides{User: "flaguser", Port: 2200, HostKeyPolicy: "accept-new"}, "myhost")
	if err != nil {
		t.Fatal(err)
	}
	if dials[0].User != "flaguser" || dials[0].Port != 2200 || dials[0].HostKeyPolicy != "accept-new" {
		t.Errorf("flag override: %+v", dials[0])
	}
	if nodes[1].User != "worker1" {
		t.Errorf("per-node user should win over global flag: %q", nodes[1].User)
	}
}

func TestResolveAddsControlNode(t *testing.T) {
	cfg, err := ParseConfig([]byte(`
apiVersion: snc/v1
kind: NodeConfig
nodes:
  - name: w1
    address: 10.0.0.2
`), "nodes.yaml")
	if err != nil {
		t.Fatal(err)
	}
	nodes, dials, err := Resolve(cfg, FlagOverrides{}, "myhost")
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 || nodes[0].Role != RoleControl || nodes[0].Name != "myhost" {
		t.Fatalf("control node not prepended: %+v", nodes)
	}
	if nodes[0].Address != "127.0.0.1" {
		t.Errorf("control address = %q", nodes[0].Address)
	}
	if len(dials) != 2 || dials[0] != (DialConfig{}) {
		t.Errorf("control dial = %+v", dials[0])
	}
}

func TestResolveInvalidFlags(t *testing.T) {
	cfg, _ := ParseConfig([]byte(validNodes), "nodes.yaml")
	if _, _, err := Resolve(cfg, FlagOverrides{HostKeyPolicy: "bogus"}, "h"); err == nil {
		t.Error("invalid host key policy should fail")
	}
	if _, _, err := Resolve(cfg, FlagOverrides{Port: 70000}, "h"); err == nil {
		t.Error("invalid port should fail")
	}
}

func TestSudoWrap(t *testing.T) {
	// Non-root, password held, no timestamp cache: password goes to stdin, never argv.
	l := NewLocal("t")
	l.Sudo().SetRoot(false)
	l.Sudo().SetPassword("s3cr3t")
	argv, stdin, env := l.Sudo().wrapSudo([]string{"id"}, []byte("more"), RunOptions{Sudo: true, Env: map[string]string{"A": "1"}})
	if len(argv) < 6 || argv[0] != "sudo" || argv[1] != "-S" || argv[2] != "-p" || argv[3] != "" || argv[4] != "--" {
		t.Fatalf("argv = %v", argv)
	}
	joined := strings.Join(argv, " ")
	if strings.Contains(joined, "s3cr3t") {
		t.Fatalf("password leaked into argv: %v", argv)
	}
	if string(stdin) != "s3cr3t\nmore" {
		t.Errorf("stdin = %q", stdin)
	}
	if env != nil {
		t.Errorf("env should be applied via sudo env: %v", env)
	}
	if !strings.Contains(joined, "env A=1 id") {
		t.Errorf("env not wrapped: %v", argv)
	}

	// NOPASSWD / cached timestamp: sudo -n, no password on stdin.
	l.Sudo().MarkNoPrompt()
	argv, stdin, _ = l.Sudo().wrapSudo([]string{"id"}, nil, RunOptions{Sudo: true})
	if !reflect.DeepEqual(argv, []string{"sudo", "-n", "--", "id"}) {
		t.Errorf("noprompt argv = %v", argv)
	}
	if len(stdin) != 0 {
		t.Errorf("noprompt stdin = %q", stdin)
	}

	// Root: no sudo prefix at all.
	l.Sudo().SetRoot(true)
	argv, _, _ = l.Sudo().wrapSudo([]string{"id"}, nil, RunOptions{Sudo: true})
	if !reflect.DeepEqual(argv, []string{"id"}) {
		t.Errorf("root argv = %v", argv)
	}

	// Not privileged: env prefix only.
	l.Sudo().SetRoot(false)
	argv, _, _ = l.Sudo().wrapSudo([]string{"id"}, nil, RunOptions{Sudo: false, Env: map[string]string{"K": "V"}})
	if len(argv) != 3 || argv[0] != "env" || argv[1] != "K=V" || argv[2] != "id" {
		t.Errorf("unprivileged env argv = %v", argv)
	}
}

func TestTrySudoPassword(t *testing.T) {
	// Local executor running as non-root: a wrong password must be rejected.
	if os.Geteuid() == 0 {
		t.Skip("running as root; sudo prompt paths are not exercised")
	}
	l := NewLocal("t")
	l.Sudo().SetRoot(false)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := TrySudoPassword(ctx, l, l.Sudo(), "")
	if err != ErrEmptyPassword {
		t.Errorf("empty password: err = %v, want ErrEmptyPassword", err)
	}
}

func TestLocalRun(t *testing.T) {
	l := NewLocal("test")
	ctx := context.Background()

	res, err := l.Run(ctx, []string{"sh", "-c", "echo out; echo err >&2; exit 3"}, RunOptions{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.ExitCode != 3 || strings.TrimSpace(res.Stdout) != "out" || strings.TrimSpace(res.Stderr) != "err" {
		t.Errorf("result = %+v", res)
	}

	// Missing binary: exit 127, no transport error.
	res, err = l.Run(ctx, []string{"definitely-not-a-binary-xyz"}, RunOptions{})
	if err != nil {
		t.Fatalf("missing binary: %v", err)
	}
	if res.ExitCode != 127 {
		t.Errorf("missing binary exit = %d", res.ExitCode)
	}

	// Timeout via ctx.
	ctx2, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	_, err = l.Run(ctx2, []string{"sleep", "5"}, RunOptions{})
	if err == nil {
		t.Error("expected timeout error")
	}

	// Empty argv.
	if _, err := l.Run(ctx, nil, RunOptions{}); err == nil {
		t.Error("empty argv should fail")
	}
}

func TestLocalStartAndStop(t *testing.T) {
	l := NewLocal("test")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var lines []string
	h, err := l.Start(ctx, []string{"sh", "-c", "echo one; echo two; exit 4"}, RunOptions{}, func(line string) {
		lines = append(lines, line)
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	res := h.Wait()
	if res.ExitCode != 4 {
		t.Errorf("exit = %d", res.ExitCode)
	}
	if !reflect.DeepEqual(lines, []string{"one", "two"}) {
		t.Errorf("lines = %v", lines)
	}

	// Stop a long-running process.
	h2, err := l.Start(ctx, []string{"sleep", "30"}, RunOptions{}, nil)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := h2.Stop(); err != nil {
		t.Errorf("Stop: %v", err)
	}
}

func TestLocalCopy(t *testing.T) {
	l := NewLocal("test")
	dir := t.TempDir()
	src := filepath.Join(dir, "src.bin")
	dst := filepath.Join(dir, "sub", "dst.bin")
	if err := os.WriteFile(src, []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := l.Copy(context.Background(), src, dst, 0o755); err != nil {
		t.Fatalf("Copy: %v", err)
	}
	data, err := os.ReadFile(dst)
	if err != nil || string(data) != "payload" {
		t.Fatalf("dst content = %q, %v", data, err)
	}
	st, _ := os.Stat(dst)
	if st.Mode().Perm() != 0o755 {
		t.Errorf("mode = %o", st.Mode().Perm())
	}
	if err := l.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func TestShellJoin(t *testing.T) {
	got := shellJoin([]string{"echo", "hello world", "it's", "", "safe/arg"})
	want := `echo 'hello world' 'it'\''s' '' safe/arg`
	if got != want {
		t.Errorf("shellJoin = %q, want %q", got, want)
	}
}

func TestParseConfigNICs(t *testing.T) {
	// Append the nics map to worker w1 (indent matches w1 fields).
	doc := strings.Replace(validNodes, "    labels: { rack: a1 }\n", "    labels: { rack: a1 }\n    nics:\n      eth0: 10.0.0.10\n      eth1: 10.1.0.10\n", 1)
	cfg, err := ParseConfig([]byte(doc), "nodes.yaml")
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	nodes, _, err := Resolve(cfg, FlagOverrides{}, "myhost")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	w1 := nodes[1]
	if w1.Nics["eth0"] != "10.0.0.10" || w1.Nics["eth1"] != "10.1.0.10" {
		t.Errorf("nics = %+v", w1.Nics)
	}
	bad := map[string]string{
		"invalid address": strings.Replace(doc, "eth1: 10.1.0.10", "eth1: nope", 1),
		"empty nic":       strings.Replace(doc, "      eth0: 10.0.0.10\n", "      \"\": 10.0.0.10\n", 1),
	}
	for name, d := range bad {
		if _, err := ParseConfig([]byte(d), "nodes.yaml"); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}
