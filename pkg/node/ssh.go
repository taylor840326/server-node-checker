package node

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

var knownHostsMu sync.Mutex

// SSH runs commands on a remote node over a pure-Go SSH connection.
type SSH struct {
	node   Node
	cfg    DialConfig
	client *ssh.Client
	sudo   Sudo
	mu     sync.Mutex
}

// DialSSH connects to the node and determines whether the remote user is root.
func DialSSH(ctx context.Context, n Node, cfg DialConfig) (*SSH, error) {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 10 * time.Second
	}
	if cfg.Port == 0 {
		cfg.Port = 22
	}
	if cfg.User == "" {
		cfg.User = "root"
	}
	if cfg.HostKeyPolicy == "" {
		cfg.HostKeyPolicy = "accept-new"
	}
	auth, err := sshAuth(cfg.Key)
	if err != nil {
		return nil, err
	}
	cb, err := hostKeyCallback(cfg.KnownHostsPath, cfg.HostKeyPolicy)
	if err != nil {
		return nil, err
	}
	cc := &ssh.ClientConfig{
		User:            cfg.User,
		Auth:            auth,
		HostKeyCallback: cb,
		Timeout:         cfg.Timeout,
	}
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	d := net.Dialer{Timeout: cfg.Timeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("ssh dial %s: %w", addr, err)
	}
	_ = conn.SetDeadline(time.Now().Add(cfg.Timeout))
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, cc)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("ssh handshake %s: %w", addr, err)
	}
	_ = conn.SetDeadline(time.Time{})
	e := &SSH{node: n, cfg: cfg, client: ssh.NewClient(c, chans, reqs)}
	// Determine remote uid; a failure here is not fatal, sudo probing will follow.
	if res, err := e.Run(ctx, []string{"id", "-u"}, RunOptions{Sudo: false, Timeout: cfg.Timeout}); err == nil && res.ExitCode == 0 {
		e.sudo.SetRoot(strings.TrimSpace(res.Stdout) == "0")
	}
	return e, nil
}

func sshAuth(keyPath string) ([]ssh.AuthMethod, error) {
	var methods []ssh.AuthMethod
	if keyPath != "" {
		b, err := os.ReadFile(keyPath)
		if err != nil {
			return nil, fmt.Errorf("read ssh key %s: %w", keyPath, err)
		}
		signer, err := ssh.ParsePrivateKey(b)
		if err != nil {
			return nil, fmt.Errorf("parse ssh key %s: %w (passphrase-protected keys are not supported)", keyPath, err)
		}
		methods = append(methods, ssh.PublicKeys(signer))
	}
	if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
		if conn, err := net.DialTimeout("unix", sock, 2*time.Second); err == nil {
			ag := agent.NewClient(conn)
			methods = append(methods, ssh.PublicKeysCallback(ag.Signers))
		}
	}
	if len(methods) == 0 {
		return nil, errors.New("no SSH authentication method: pass --ssh-key or start ssh-agent")
	}
	return methods, nil
}

func appendKnownHost(path, hostname string, key ssh.PublicKey) error {
	knownHostsMu.Lock()
	defer knownHostsMu.Unlock()
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("known_hosts: %w", err)
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("known_hosts: %w", err)
	}
	defer f.Close()
	line := knownhosts.Line([]string{knownhosts.Normalize(hostname)}, key)
	if _, err := f.WriteString(line + "\n"); err != nil {
		return fmt.Errorf("known_hosts: %w", err)
	}
	return nil
}

func hostKeyCallback(path, policy string) (ssh.HostKeyCallback, error) {
	if path == "" {
		home, _ := os.UserHomeDir()
		path = filepath.Join(home, ".ssh", "known_hosts")
	}
	if policy == "strict" {
		cb, err := knownhosts.New(path)
		if err != nil {
			return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
				return fmt.Errorf("host key verification failed (strict): %w", err)
			}, nil
		}
		return cb, nil
	}
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		if cb, err := knownhosts.New(path); err == nil {
			herr := cb(hostname, remote, key)
			if herr == nil {
				return nil
			}
			var ke *knownhosts.KeyError
			if errors.As(herr, &ke) && len(ke.Want) == 0 {
				return appendKnownHost(path, hostname, key)
			}
			return herr
		}
		return appendKnownHost(path, hostname, key)
	}, nil
}

// Name implements Executor.
func (e *SSH) Name() string {
	host := e.node.Address
	if host == "" {
		host = e.node.Name
	}
	return "ssh:" + host
}

// IsRoot implements RemoteInfo.
func (e *SSH) IsRoot() bool { return e.sudo.IsRoot() }

// NeedsSudo implements RemoteInfo.
func (e *SSH) NeedsSudo() bool { return e.sudo.NeedsSudo() }

// HasSudoPassword implements RemoteInfo.
func (e *SSH) HasSudoPassword() bool { return e.sudo.HasSudoPassword() }

// Sudo exposes the in-memory sudo state for preflight.
func (e *SSH) Sudo() *Sudo { return &e.sudo }

func (e *SSH) buildRemote(argv2 []string, opts RunOptions, env map[string]string) string {
	cmd := shellJoin(withEnv(argv2, env))
	if opts.Dir != "" {
		cmd = "cd " + quoteArg(opts.Dir) + " && " + cmd
	}
	return cmd
}

// Run implements Executor.
func (e *SSH) Run(ctx context.Context, argv []string, opts RunOptions) (Result, error) {
	if len(argv) == 0 {
		return Result{ExitCode: -1}, errors.New("empty command")
	}
	if opts.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}
	argv2, stdin, env := e.sudo.wrapSudo(argv, opts.Stdin, opts)
	remote := e.buildRemote(argv2, opts, env)
	sess, err := e.client.NewSession()
	if err != nil {
		return Result{ExitCode: -1}, fmt.Errorf("ssh session: %w", err)
	}
	defer sess.Close()
	sess.Stdin = bytes.NewReader(stdin)
	var out, errb bytes.Buffer
	sess.Stdout = &out
	sess.Stderr = &errb
	start := time.Now()
	done := make(chan error, 1)
	go func() { done <- sess.Run(remote) }()
	select {
	case err = <-done:
	case <-ctx.Done():
		_ = sess.Close()
		<-done
		return Result{ExitCode: -1, Stdout: out.String(), Stderr: errb.String(), Duration: time.Since(start)}, ctx.Err()
	}
	res := Result{Stdout: out.String(), Stderr: errb.String(), Duration: time.Since(start)}
	if err != nil {
		var ee *ssh.ExitError
		if errors.As(err, &ee) {
			res.ExitCode = ee.ExitStatus()
			return res, nil
		}
		res.ExitCode = -1
		return res, err
	}
	return res, nil
}

type sshHandle struct {
	e      *SSH
	sess   *ssh.Session
	done   chan struct{}
	mu     sync.Mutex
	res    Result
	err    error
	stdout bytes.Buffer
	stderr bytes.Buffer
	pid    int64
}

// Start implements Executor. The remote command is prefixed with a PID marker
// so Stop can terminate the remote process (and its children via stress-ng's
// own signal handling) from another SSH session.
func (e *SSH) Start(ctx context.Context, argv []string, opts RunOptions, onLine func(string)) (Handle, error) {
	if len(argv) == 0 {
		return nil, errors.New("empty command")
	}
	argv2, stdin, env := e.sudo.wrapSudo(argv, opts.Stdin, opts)
	remote := e.buildRemote(argv2, opts, env)
	sess, err := e.client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("ssh session: %w", err)
	}
	sess.Stdin = bytes.NewReader(stdin)
	outPipe, err := sess.StdoutPipe()
	if err != nil {
		_ = sess.Close()
		return nil, err
	}
	errPipe, err := sess.StderrPipe()
	if err != nil {
		_ = sess.Close()
		return nil, err
	}
	if err := sess.Start("echo __SNC_PID__=$$; exec " + remote); err != nil {
		_ = sess.Close()
		return nil, err
	}
	h := &sshHandle{e: e, sess: sess, done: make(chan struct{})}
	start := time.Now()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(outPipe)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		first := true
		for sc.Scan() {
			line := sc.Text()
			if first {
				first = false
				if strings.HasPrefix(line, "__SNC_PID__=") {
					h.mu.Lock()
					h.pid, _ = strconv.ParseInt(strings.TrimPrefix(line, "__SNC_PID__="), 10, 64)
					h.mu.Unlock()
					continue
				}
			}
			h.mu.Lock()
			h.stdout.WriteString(line + "\n")
			h.mu.Unlock()
			if onLine != nil {
				onLine(line)
			}
		}
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(&h.stderr, errPipe)
	}()
	go func() {
		waitErr := sess.Wait()
		wg.Wait()
		h.mu.Lock()
		h.res = Result{Stdout: h.stdout.String(), Stderr: h.stderr.String(), Duration: time.Since(start)}
		if waitErr != nil {
			var ee *ssh.ExitError
			if errors.As(waitErr, &ee) {
				h.unescapedExit(ee)
			} else {
				h.res.ExitCode = -1
				h.err = waitErr
			}
		}
		h.mu.Unlock()
		close(h.done)
	}()
	go func() {
		select {
		case <-ctx.Done():
			_ = sess.Close()
		case <-h.done:
		}
	}()
	return h, nil
}

func (h *sshHandle) unescapedExit(ee *ssh.ExitError) {
	h.res.ExitCode = ee.ExitStatus()
}

// Wait implements Handle.
func (h *sshHandle) Wait() Result {
	<-h.done
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.res
}

// Stop sends SIGTERM to the remote process, escalating to SIGKILL after 5s.
func (h *sshHandle) Stop() error {
	h.mu.Lock()
	pid := h.pid
	h.mu.Unlock()
	if pid <= 0 {
		select {
		case <-h.done:
		default:
			_ = h.sess.Close()
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = h.e.Run(ctx, []string{"kill", "-TERM", strconv.FormatInt(pid, 10)}, RunOptions{})
	select {
	case <-h.done:
		return nil
	case <-time.After(5 * time.Second):
		_, _ = h.e.Run(ctx, []string{"kill", "-KILL", strconv.FormatInt(pid, 10)}, RunOptions{})
		return nil
	}
}

// Copy implements Executor using SFTP.
func (e *SSH) Copy(ctx context.Context, localPath, remotePath string, mode fs.FileMode) error {
	f, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer f.Close()
	sc, err := sftp.NewClient(e.client)
	if err != nil {
		return fmt.Errorf("sftp: %w", err)
	}
	defer sc.Close()
	if dir := filepath.Dir(remotePath); dir != "" && dir != "." {
		if err := sc.MkdirAll(dir); err != nil {
			return fmt.Errorf("sftp mkdir %s: %w", dir, err)
		}
	}
	rf, err := sc.OpenFile(remotePath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return fmt.Errorf("sftp open %s: %w", remotePath, err)
	}
	if _, err := io.Copy(rf, f); err != nil {
		_ = rf.Close()
		return fmt.Errorf("sftp copy: %w", err)
	}
	if err := rf.Close(); err != nil {
		return err
	}
	if err := sc.Chmod(remotePath, mode); err != nil {
		return fmt.Errorf("sftp chmod: %w", err)
	}
	return nil
}

// Close implements Executor.
func (e *SSH) Close() error { return e.client.Close() }

var _ Executor = (*SSH)(nil)
