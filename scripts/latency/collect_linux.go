package main

import (
	"context"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"charm.land/cvt"
	"github.com/creack/pty"

	"github.com/lealencar/lazydb/scripts/internal/latency"
)

func identify(binary string) (latency.Capture, error) {
	info, err := buildinfo.ReadFile(binary)
	if err != nil {
		return latency.Capture{}, err
	}
	if info.Path != "github.com/lealencar/lazydb/cmd/lazydb" {
		return latency.Capture{}, errors.New("expected a lazydb executable")
	}
	settings := make(map[string]string)
	for _, s := range info.Settings {
		settings[s.Key] = s.Value
	}
	if settings["vcs.revision"] == "" || settings["vcs.modified"] != "false" {
		return latency.Capture{}, errors.New("build from a clean checkout with -buildvcs=true")
	}
	if settings["GOOS"] != "linux" || settings["GOARCH"] != runtime.GOARCH ||
		settings["CGO_ENABLED"] != "0" || settings["-trimpath"] != "true" {
		return latency.Capture{}, errors.New("use a native Linux build with CGO_ENABLED=0 and -trimpath")
	}
	kernel, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return latency.Capture{}, err
	}
	cpu, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return latency.Capture{}, err
	}
	h := latency.Host{
		Kernel: strings.TrimSpace(string(kernel)), Arch: runtime.GOARCH,
		CPUs: runtime.NumCPU(), Toolchain: info.GoVersion,
		Build: fmt.Sprintf("CGO_ENABLED=0 -trimpath %s %s, collector %s", settings["-compiler"],
			settings["GO"+strings.ToUpper(runtime.GOARCH)], runtime.Version()),
	}
	for line := range strings.Lines(string(cpu)) {
		key, value, ok := strings.Cut(line, ":")
		if ok && (strings.TrimSpace(key) == "model name" || strings.TrimSpace(key) == "Hardware") {
			h.CPU = strings.TrimSpace(value)
			break
		}
	}
	if h.CPU == "" {
		return latency.Capture{}, errors.New("no CPU model or hardware label in /proc/cpuinfo")
	}
	return latency.Capture{Revision: settings["vcs.revision"], Host: h, Fixture: latency.Fixture, Rounds: latency.Rounds, Moves: latency.Moves}, nil
}

func collect(path string) (latency.Capture, error) {
	binary, err := filepath.Abs(path)
	if err != nil {
		return latency.Capture{}, err
	}
	r, err := identify(binary)
	if err != nil {
		return latency.Capture{}, err
	}
	runtime.GOMAXPROCS(2)
	for i := 0; i <= latency.Rounds; i++ {
		s, version, err := pair(binary)
		if err != nil {
			return latency.Capture{}, fmt.Errorf("round %d (0 is warm-up): %w", i, err)
		}
		if i == 0 {
			r.Version = version
			continue
		}
		if version != r.Version {
			return latency.Capture{}, errors.New("CLI version changed during collection")
		}
		r.Samples = append(r.Samples, s)
	}
	return r, r.Validate()
}

func pair(binary string) (latency.Sample, string, error) {
	dir, err := os.MkdirTemp("", "lazydb-latency-")
	if err != nil {
		return latency.Sample{}, "", err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	command := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Dir = dir
		cmd.Env = []string{
			"HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "TMPDIR=" + dir, "LANG=C.UTF-8",
			"TERM=xterm-256color", "LAZYDB_REDUCE_MOTION=1", "LAZYDB_MOUSE=0",
			"GOMAXPROCS=2", "GOGC=100",
		}
		return cmd
	}
	cmd := command("--help", "--json")
	start := time.Now()
	output, err := cmd.Output()
	s := latency.Sample{Discovery: time.Since(start).Nanoseconds()}
	if err != nil {
		return s, "", fmt.Errorf("CLI discovery: %w", err)
	}
	s.DiscoveryRSS = peakRSS(cmd)
	var guide struct {
		Version  string
		Commands []struct{ Name string }
	}
	if json.Unmarshal(output, &guide) != nil || guide.Version == "" || len(guide.Commands) == 0 {
		return s, "", errors.New("missing CLI discovery JSON, version or commands")
	}
	if err := demo(command("--demo"), &s); err != nil {
		if ctx.Err() != nil {
			return s, "", fmt.Errorf("%w: %v", ctx.Err(), err)
		}
		return s, "", err
	}
	return s, guide.Version, nil
}

// Linux wait4 reports the individual child's lifetime high-water mark in KiB.
func peakRSS(cmd *exec.Cmd) int64 {
	return int64(cmd.ProcessState.SysUsage().(*syscall.Rusage).Maxrss)
}

// Use the visible selection and the record indicator together. Both must
// change after each key, even if a redraw is split across PTY reads.
func selected(frame string, row int) bool {
	line := strings.Join(strings.Fields(frame), " ")
	return strings.Contains(line, fmt.Sprintf("› %d ", 100+row)) &&
		strings.Contains(line, fmt.Sprintf("RECORD %d/7", row)) &&
		strings.Contains(line, "7 rows") && strings.Contains(line, "211.25") &&
		strings.Contains(line, "ctrl+k palette")
}

func demo(cmd *exec.Cmd, s *latency.Sample) error {
	screen := cvt.NewEmulator(80, 24)
	// Drain terminal probe replies without injecting any keys.
	done := make(chan struct{})
	go func() {
		io.Copy(io.Discard, screen)
		close(done)
	}()
	defer func() {
		screen.Close()
		<-done
	}()

	start := time.Now()
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 80, Rows: 24})
	if err != nil {
		return err
	}
	defer master.Close()
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	var buf [16384]byte
	wait := func(row int) error {
		for {
			n, err := master.Read(buf[:])
			if err != nil {
				return fmt.Errorf("waiting for demo order %d: %w", 100+row, err)
			}
			if _, err := screen.Write(buf[:n]); err != nil {
				return err
			}
			if selected(screen.String(), row) {
				return nil
			}
		}
	}
	if err := wait(1); err != nil {
		return err
	}
	s.Frame = time.Since(start).Nanoseconds()
	for i := range latency.Moves {
		key, row := "\x1b[B", i+2
		if i >= latency.Moves/2 {
			key, row = "\x1b[A", latency.Moves-i
		}
		start = time.Now()
		if _, err := master.WriteString(key); err != nil {
			return err
		}
		if err := wait(row); err != nil {
			return err
		}
		s.Keys = append(s.Keys, time.Since(start).Nanoseconds())
	}
	if _, err := master.WriteString("q"); err != nil {
		return err
	}
	// Linux may return EIO when the last slave closes. Require a clean exit.
	if _, err := io.Copy(io.Discard, master); err != nil && !errors.Is(err, syscall.EIO) {
		return err
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("demo quit: %w", err)
	}
	s.DemoRSS = peakRSS(cmd)
	return nil
}
