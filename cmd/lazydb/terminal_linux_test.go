package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/creack/pty"
)

type demoTerminal struct {
	t      *testing.T
	ctx    context.Context
	cancel context.CancelFunc
	cmd    *exec.Cmd
	master *os.File
	screen *cvt.Emulator
}

// Re-enter the actual binary entry point, including CLI argument parsing,
// signal handling and terminal setup. Never inherit a profile or target.
func startTerminal(t *testing.T, args ...string) *demoTerminal {
	t.Helper()
	return startTerminalWithTimeout(t, 20*time.Second, args...)
}

func startTerminalWithTimeout(t *testing.T, timeout time.Duration, args ...string) *demoTerminal {
	t.Helper()
	if os.Getenv("LAZYDB_TEST_PTY") == "1" {
		os.Args = append([]string{"lazydb"}, args...)
		main()
	}
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+regexp.QuoteMeta(t.Name())+"$")
	dir := t.TempDir()
	cmd.Dir = dir
	cmd.Env = []string{
		"HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "TMPDIR=" + dir, "PATH=/bin:/usr/bin",
		"TERM=xterm-256color", "LAZYDB_TEST_PTY=1", "LAZYDB_REDUCE_MOTION=1",
		"LAZYDB_MOUSE=0", "GOMAXPROCS=2", "GORACE=atexit_sleep_ms=0", "VISUAL=/bin/sh ./editor",
	}
	// StartWithSize creates a new session. Kill the whole process group on
	// timeout so an editor blocked in read cannot keep the PTY open.
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			cancel()
			cmd.Wait()
		}
		master.Close()
	})

	// Apply cursor motion, partial redraws and screen switches. Drain replies
	// to terminal probes separately so only the test sends keyboard input.
	screen := cvt.NewEmulator(80, 24)
	done := make(chan struct{})
	go func() {
		io.Copy(io.Discard, screen)
		close(done)
	}()
	t.Cleanup(func() {
		screen.Close()
		<-done
	})
	return &demoTerminal{t: t, ctx: ctx, cancel: cancel, cmd: cmd, master: master, screen: screen}
}

func (p *demoTerminal) resize(cols, rows int) {
	p.t.Helper()
	p.screen.Resize(cols, rows)
	if err := pty.Setsize(p.master, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)}); err != nil {
		p.t.Fatal(err)
	}
}

func (p *demoTerminal) send(keys string) {
	p.t.Helper()
	if _, err := p.master.WriteString(keys); err != nil {
		p.t.Fatalf("send keys: %v", err)
	}
}

func (p *demoTerminal) read() error {
	var buf [16384]byte
	n, err := p.master.Read(buf[:])
	if _, writeErr := p.screen.Write(buf[:n]); writeErr != nil {
		p.t.Fatal(writeErr)
	}
	return err
}

// Keep line breaks but ignore variable padding, e.g. before numeric cells.
var padding = regexp.MustCompile(" +")

// All cues must be on the same visible screen. A previous screen may have
// shown the same table, query or dialog.
func (p *demoTerminal) expect(cues ...string) {
	p.t.Helper()
	for {
		if err := p.read(); err != nil {
			waitErr := p.cmd.Wait()
			p.t.Fatalf("%dx%d waiting for %q: PTY %v, child %v (%v), context %v\n%s",
				p.screen.Width(), p.screen.Height(), cues, err, p.cmd.ProcessState, waitErr, p.ctx.Err(), p.screen.String())
		}
		frame := padding.ReplaceAllString(p.screen.String(), " ")
		match := true
		for _, cue := range cues {
			if !strings.Contains(frame, cue) {
				match = false
				break
			}
		}
		if match {
			return
		}
	}
}

func (p *demoTerminal) quit() {
	p.t.Helper()
	p.send("\x03")
	p.expect("Quit with unsaved SQL?", "ctrl+y quit", "esc cancel")
	p.send("\x19")
	// Linux reports EIO on the master after the last slave closes. Only
	// accept that here, alongside a clean exit and a restored terminal.
	for {
		if err := p.read(); err != nil {
			if !errors.Is(err, syscall.EIO) && !errors.Is(err, io.EOF) {
				p.t.Fatal(err)
			}
			break
		}
	}
	if err := p.cmd.Wait(); err != nil || p.ctx.Err() != nil || p.screen.IsAltScreen() || p.screen.CursorHidden() {
		p.t.Fatalf("quit: child %v, context %v, alternate screen %t, cursor hidden %t",
			err, p.ctx.Err(), p.screen.IsAltScreen(), p.screen.CursorHidden())
	}
}
