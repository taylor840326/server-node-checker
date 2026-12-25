package connectivity

import (
	"context"
	"errors"
	"io/fs"
	"testing"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
)

type fakeExec struct {
	result node.Result
	err    error
	argv   []string
}

func (f *fakeExec) Name() string { return "fake" }
func (f *fakeExec) Run(ctx context.Context, argv []string, opts node.RunOptions) (node.Result, error) {
	f.argv = argv
	return f.result, f.err
}
func (f *fakeExec) Start(ctx context.Context, argv []string, opts node.RunOptions, onLine func(string)) (node.Handle, error) {
	return nil, errors.New("not used")
}
func (f *fakeExec) Copy(ctx context.Context, localPath, remotePath string, mode fs.FileMode) error {
	return nil
}
func (f *fakeExec) Close() error { return nil }

func TestCollect(t *testing.T) {
	f := &fakeExec{result: node.Result{Stdout: "Linux\n"}}
	d, err := New().Collect(context.Background(), &plugin.Env{Exec: f})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.argv) != 2 || f.argv[0] != "uname" || f.argv[1] != "-s" {
		t.Errorf("argv = %v", f.argv)
	}
	if d.Metrics["exit_code"] != 0 || d.Labels["kernel"] != "Linux" || d.Evidence != "uname -s" {
		t.Errorf("data = %+v", d)
	}

	if _, err := New().Collect(context.Background(), &plugin.Env{Exec: &fakeExec{err: errors.New("ssh down")}}); err == nil {
		t.Error("expected error")
	}
}

func TestDescribeAndTrim(t *testing.T) {
	if got := New().(plugin.Describer).Describe(nil, time.Hour); got != "ssh key auth · sudo · snc binary dispatch · sha256 verify" {
		t.Errorf("Describe = %q", got)
	}
	if trim("Linux \r\n") != "Linux" || trim("") != "" {
		t.Error("trim")
	}
}
