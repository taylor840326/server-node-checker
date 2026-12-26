// Package node abstracts command execution on target nodes: a local executor
// for the control node and a pure-Go SSH executor for remote workers
// (docs/architecture/architecture.md §3).
package node

import (
	"context"
	"io/fs"
	"time"
)

// Role is "control" (executed locally) or "worker" (executed over SSH).
type Role string

const (
	RoleControl Role = "control"
	RoleWorker  Role = "worker"
)

// Node is a resolved target node.
type Node struct {
	Name    string            `json:"name"`
	Address string            `json:"address"`
	Role    Role              `json:"role"`
	User    string            `json:"user,omitempty"`
	Port    int               `json:"port,omitempty"`
	Key     string            `json:"-"`
	Labels  map[string]string `json:"labels,omitempty"`
	RDMA    []string          `json:"rdmaDevices,omitempty"`
	Nics    map[string]string `json:"nics,omitempty"`
}

// RunOptions controls one command execution.
type RunOptions struct {
	Sudo    bool
	Stdin   []byte
	Env     map[string]string
	Dir     string
	Timeout time.Duration
}

// Result is the outcome of a finished command.
type Result struct {
	ExitCode int
	Stdout   string
	Stderr   string
	Duration time.Duration
}

// Handle is a running command started with Executor.Start.
type Handle interface {
	Wait() Result
	Stop() error
}

// Executor runs commands on one node. Run returns a non-nil error only for
// transport/start failures; a non-zero exit code is reported in Result.
type Executor interface {
	Name() string
	Run(ctx context.Context, argv []string, opts RunOptions) (Result, error)
	Start(ctx context.Context, argv []string, opts RunOptions, onLine func(string)) (Handle, error)
	Copy(ctx context.Context, localPath, remotePath string, mode fs.FileMode) error
	Close() error
}

// RemoteInfo exposes node-level metadata executors know after dialing.
type RemoteInfo interface {
	IsRoot() bool
	HasSudoPassword() bool
	NeedsSudo() bool
}
