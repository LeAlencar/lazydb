package secretref

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// ErrProviderMissing is returned only when executable lookup failed.
// A nonzero exit cannot establish whether an item is missing or locked.
var ErrProviderMissing = errors.New("secret provider CLI not found on PATH")

var errRead = errors.New("cannot read secret, check provider authentication, permissions and the referenced field")

// Accept one provider-added line ending on whole URL reads.
func run(ctx context.Context, name string, args []string, env ...string) (string, error) {
	value, err := runRaw(ctx, name, args, env...)
	if strings.HasSuffix(value, "\n") {
		value = strings.TrimSuffix(value[:len(value)-1], "\r")
	}
	return value, err
}

// Run without a shell. nil stdin and stderr connect to the null device,
// keeping prompts away from SQL, MCP requests and the user's terminal.
// WaitDelay bounds pipe cleanup if a descendant inherits stdout.
func runRaw(ctx context.Context, name string, args []string, env ...string) (string, error) {
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(child, name, args...)
	cmd.Env = append(cmd.Environ(), env...)
	cmd.WaitDelay = 250 * time.Millisecond
	out := &boundedOutput{data: make([]byte, 0, maxURLBytes+2), cancel: cancel}
	cmd.Stdout = out
	err := cmd.Run()
	defer clear(out.data)
	if errors.Is(err, exec.ErrNotFound) {
		return "", ErrProviderMissing
	}
	if err != nil || child.Err() != nil {
		return "", errRead
	}
	return string(out.data), nil
}

type boundedOutput struct {
	data   []byte
	cancel context.CancelFunc
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	if len(b.data)+len(p) > maxURLBytes+2 {
		b.cancel()
		return 0, errRead
	}
	b.data = append(b.data, p...)
	return len(p), nil
}
