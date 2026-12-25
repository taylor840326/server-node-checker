package node

import (
	"bytes"
	"context"
	"sync"
)

// Sudo holds in-memory privilege state for one executor. Passwords are kept
// only in process memory and are never logged, reported or put in argv (D-26).
type Sudo struct {
	mu       sync.RWMutex
	root     bool
	password []byte
	noPrompt bool
}

// SetRoot marks whether the execution user is already uid 0.
func (s *Sudo) SetRoot(v bool) { s.mu.Lock(); s.root = v; s.mu.Unlock() }

// IsRoot reports whether commands run as root without sudo.
func (s *Sudo) IsRoot() bool { s.mu.RLock(); defer s.mu.RUnlock(); return s.root }

// NeedsSudo reports whether privilege elevation is required.
func (s *Sudo) NeedsSudo() bool { return !s.IsRoot() }

// SetPassword stores the sudo password in memory.
func (s *Sudo) SetPassword(pw string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.password = []byte(pw)
}

// HasSudoPassword reports whether an in-memory sudo password is held.
func (s *Sudo) HasSudoPassword() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.password) > 0
}

// MarkNoPrompt records that `sudo -n` works (NOPASSWD or cached timestamp).
func (s *Sudo) MarkNoPrompt() { s.mu.Lock(); s.noPrompt = true; s.password = nil; s.mu.Unlock() }

// forget wipes any stored password.
func (s *Sudo) forget() {
	s.mu.Lock()
	for i := range s.password {
		s.password[i] = 0
	}
	s.password = nil
	s.mu.Unlock()
}

// wrapSudo turns argv/stdin/env into the privileged command line. It returns
// the final argv (with `sudo` and `env` prefixes as needed), stdin bytes and the
// environment map still to be applied locally.
func (s *Sudo) wrapSudo(argv []string, stdin []byte, opts RunOptions) ([]string, []byte, map[string]string) {
	if !opts.Sudo || s.IsRoot() {
		return withEnv(argv, opts.Env), stdin, opts.Env
	}
	s.mu.RLock()
	pw := append([]byte(nil), s.password...)
	noPrompt := s.noPrompt
	s.mu.RUnlock()

	var sudoArgs []string
	if len(pw) > 0 && !noPrompt {
		sudoArgs = []string{"sudo", "-S", "-p", "", "--"}
		in := make([]byte, 0, len(pw)+1+len(stdin))
		in = append(in, pw...)
		in = append(in, '\n')
		in = append(in, stdin...)
		stdin = in
	} else {
		sudoArgs = []string{"sudo", "-n", "--"}
	}
	var envArgs []string
	envArgs = append(envArgs, "env")
	for k, v := range opts.Env {
		envArgs = append(envArgs, k+"="+v)
	}
	final := make([]string, 0, len(sudoArgs)+len(envArgs)+len(argv))
	final = append(final, sudoArgs...)
	if len(opts.Env) > 0 {
		final = append(final, envArgs...)
	}
	final = append(final, argv...)
	return final, stdin, nil
}

func withEnv(argv []string, env map[string]string) []string {
	if len(env) == 0 {
		return argv
	}
	out := make([]string, 0, len(env)+1+len(argv))
	out = append(out, "env")
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	out = append(out, argv...)
	return out
}

// TrySudoPassword validates pw with `sudo -S -p ” -v` and then checks whether
// `sudo -n true` works. If the timestamp cache works, no password is retained
// (subsequent commands use `sudo -n`); otherwise the password stays in memory
// for per-command `sudo -S` use.
func TrySudoPassword(ctx context.Context, e Executor, s *Sudo, pw string) error {
	if pw == "" {
		return ErrEmptyPassword
	}
	res, err := e.Run(ctx, []string{"sudo", "-S", "-p", "", "-v"}, RunOptions{Stdin: []byte(pw + "\n")})
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return errPasswordRejected
	}
	// Best effort: if the sudo timestamp is cached globally, drop the password.
	if res2, err2 := e.Run(ctx, []string{"sudo", "-n", "true"}, RunOptions{}); err2 == nil && res2.ExitCode == 0 {
		s.MarkNoPrompt()
		return nil
	}
	s.SetPassword(pw)
	return nil
}

// sudoErrors are plain errors to avoid leaking sensitive context.
var (
	ErrEmptyPassword    = sudoErr("empty sudo password")
	errPasswordRejected = sudoErr("sudo password rejected")
)

type sudoErr string

func (e sudoErr) Error() string { return string(e) }

// bytesTrim is a tiny helper kept to avoid importing bytes in several files.
func bytesTrim(b []byte) []byte { return bytes.TrimSpace(b) }
