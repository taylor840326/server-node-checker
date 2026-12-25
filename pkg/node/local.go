package node

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Local runs commands on the control node without SSH.
type Local struct {
	name string
	sudo Sudo
}

// NewLocal creates a local executor; root status is derived from the uid.
func NewLocal(name string) *Local {
	l := &Local{name: name}
	l.sudo.SetRoot(os.Geteuid() == 0)
	return l
}

// Name implements Executor.
func (l *Local) Name() string { return "local:" + l.name }

// IsRoot implements RemoteInfo.
func (l *Local) IsRoot() bool { return l.sudo.IsRoot() }

// NeedsSudo implements RemoteInfo.
func (l *Local) NeedsSudo() bool { return l.sudo.NeedsSudo() }

// HasSudoPassword implements RemoteInfo.
func (l *Local) HasSudoPassword() bool { return l.sudo.HasSudoPassword() }

// Sudo exposes the in-memory sudo state for preflight.
func (l *Local) Sudo() *Sudo { return &l.sudo }

func localEnv(extra map[string]string) []string {
	env := os.Environ()
	for k, v := range extra {
		env = append(env, k+"="+v)
	}
	return env
}

// Run implements Executor.
func (l *Local) Run(ctx context.Context, argv []string, opts RunOptions) (Result, error) {
	if len(argv) == 0 {
		return Result{ExitCode: -1}, errors.New("empty command")
	}
	if opts.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}
	argv2, stdin, env := l.sudo.wrapSudo(argv, opts.Stdin, opts)
	cmd := exec.CommandContext(ctx, argv2[0], argv2[1:]...)
	cmd.Env = localEnv(env)
	cmd.Dir = opts.Dir
	cmd.Stdin = bytes.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	start := time.Now()
	err := cmd.Run()
	res := Result{Stdout: out.String(), Stderr: errb.String(), Duration: time.Since(start)}
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			// The process was killed by the context deadline; report the
			// context error rather than a signal exit code.
			res.ExitCode = -1
			return res, ctxErr
		}
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			res.ExitCode = ee.ExitCode()
			return res, nil
		}
		if errors.Is(err, exec.ErrNotFound) {
			res.ExitCode = 127
			res.Stderr = err.Error()
			return res, nil
		}
		res.ExitCode = -1
		return res, err
	}
	return res, nil
}

// lineCollector is an io.Writer that splits command output into lines,
// mirrors it to a raw buffer and invokes onLine for every complete line.
// It is used with cmd.Stdout / session.Stdout rather than StdoutPipe: Wait
// waits for these writers to drain, whereas StdoutPipe's read end is closed
// by Wait and can race with the reader when the process exits quickly.
type lineCollector struct {
	mu        sync.Mutex
	pending   []byte
	raw       bytes.Buffer
	onLine    func(string)
	intercept func(string) bool
}

func (w *lineCollector) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pending = append(w.pending, p...)
	for {
		i := bytes.IndexByte(w.pending, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimSuffix(string(w.pending[:i]), "\r")
		w.pending = w.pending[i+1:]
		w.emitLocked(line)
	}
	return len(p), nil
}

func (w *lineCollector) emitLocked(line string) {
	if w.intercept != nil && w.intercept(line) {
		return
	}
	w.raw.WriteString(line + "\n")
	if w.onLine != nil {
		w.onLine(line)
	}
}

// Close flushes a trailing partial line once the process has finished.
func (w *lineCollector) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.pending) > 0 {
		line := strings.TrimSuffix(string(w.pending), "\r")
		w.pending = nil
		w.emitLocked(line)
	}
}

func (w *lineCollector) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.raw.String()
}

type localHandle struct {
	cmd  *exec.Cmd
	done chan Result
	out  *lineCollector
	errb *lockedBuffer
}

// Start implements Executor.
func (l *Local) Start(ctx context.Context, argv []string, opts RunOptions, onLine func(string)) (Handle, error) {
	if len(argv) == 0 {
		return nil, errors.New("empty command")
	}
	argv2, stdin, env := l.sudo.wrapSudo(argv, opts.Stdin, opts)
	cmd := exec.CommandContext(ctx, argv2[0], argv2[1:]...)
	cmd.Env = localEnv(env)
	cmd.Dir = opts.Dir
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out := &lineCollector{onLine: onLine}
	errb := &lockedBuffer{}
	cmd.Stdout = out
	cmd.Stderr = errb
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	h := &localHandle{cmd: cmd, done: make(chan Result, 1), out: out, errb: errb}
	go func() {
		waitErr := cmd.Wait()
		// cmd.Wait has already drained stdout/stderr writers; flush any
		// trailing partial line before publishing the result.
		out.Close()
		res := Result{Stdout: out.String(), Stderr: errb.String(), Duration: time.Since(start)}
		if waitErr != nil {
			var ee *exec.ExitError
			if errors.As(waitErr, &ee) {
				res.ExitCode = ee.ExitCode()
			} else {
				res.ExitCode = -1
			}
		}
		h.done <- res
	}()
	return h, nil
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func (h *localHandle) Wait() Result { return <-h.done }

func (h *localHandle) Stop() error {
	pid := h.cmd.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	select {
	case <-h.done:
		return nil
	case <-time.After(5 * time.Second):
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		return nil
	}
}

// Copy implements Executor: writes localPath to remotePath on this host.
func (l *Local) Copy(_ context.Context, localPath, remotePath string, mode fs.FileMode) error {
	data, err := os.ReadFile(localPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(remotePath), 0o700); err != nil {
		return err
	}
	tmp := remotePath + ".snc.tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, remotePath)
}

// Close implements Executor.
func (l *Local) Close() error { return nil }

// Ensure interface conformance at compile time.
var _ Executor = (*Local)(nil)

// quoteArg is a shell-safe single-quote helper used for remote commands.
func quoteArg(a string) string {
	if a == "" {
		return "''"
	}
	safe := true
	for _, r := range a {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_-./:=@%+,", r)) {
			safe = false
			break
		}
	}
	if safe {
		return a
	}
	return "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
}

func shellJoin(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = quoteArg(a)
	}
	return strings.Join(parts, " ")
}
