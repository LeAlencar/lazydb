package secretref

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"time"
)

var errRead = errors.New("cannot read secret, check provider authentication, permissions and the referenced field")

// Run without a shell. nil stdin and stderr connect to the null device,
// keeping prompts away from SQL, MCP requests and the user's terminal.
// WaitDelay bounds pipe cleanup if a descendant inherits stdout.
func run(ctx context.Context, name string, args []string, env ...string) (string, error) {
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
		return "", errors.New("secret provider CLI not found on PATH")
	}
	if err != nil || child.Err() != nil {
		return "", errRead
	}
	// Accept one provider-added line ending. Preserve every other byte
	// so a second line or an oversized URL cannot be silently truncated.
	data := out.data
	if bytes.HasSuffix(data, []byte("\n")) {
		data = bytes.TrimSuffix(data[:len(data)-1], []byte("\r"))
	}
	return string(data), nil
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
