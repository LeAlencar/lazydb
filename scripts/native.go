// Run a packaged lazydb on this host without touching saved profiles.
// Usage: go run scripts/native.go [-interactive] DIST VERSION
package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

func main() {
	interactive := flag.Bool("interactive", false, "open the demo in this terminal after the CLI checks")
	flag.Parse()
	if flag.NArg() != 2 || filepath.Base(flag.Arg(1)) != flag.Arg(1) {
		fmt.Fprintln(os.Stderr, "usage: go run scripts/native.go [-interactive] DIST VERSION")
		os.Exit(2)
	}
	if err := check(flag.Arg(0), flag.Arg(1), *interactive); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func check(dir, version string, interactive bool) error {
	scratch, err := os.MkdirTemp("", "lazydb-native-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	archive := fmt.Sprintf("lazydb_%s_%s_%s", version, runtime.GOOS, runtime.GOARCH)
	binary := "lazydb"
	if runtime.GOOS == "windows" {
		archive += ".zip"
		binary += ".exe"
	} else {
		archive += ".tar.gz"
	}
	data, err := os.ReadFile(filepath.Join(dir, archive))
	if err != nil {
		return err
	}
	manifest, err := os.ReadFile(filepath.Join(dir, "sha256sums.txt"))
	if err != nil {
		return err
	}
	entry := fmt.Sprintf("%x  %s", sha256.Sum256(data), archive)
	if !slices.Contains(strings.Split(strings.ReplaceAll(string(manifest), "\r\n", "\n"), "\n"), entry) {
		return fmt.Errorf("missing or incorrect checksum for %s", archive)
	}
	fmt.Println(entry)
	path := filepath.Join(scratch, binary)
	if err := extract(data, binary, path); err != nil {
		return err
	}
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return err
	}
	want, err := packageVersion(info, version)
	if err != nil {
		return err
	}
	home := filepath.Join(scratch, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		return err
	}

	command := func(args ...string) *exec.Cmd {
		cmd := exec.Command(path, args...)
		cmd.Dir = scratch
		cmd.Env = append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+home, "APPDATA="+home,
			"USERPROFILE="+home, "LOCALAPPDATA="+home, "TEA_TRACE=", "TEA_DEBUG=",
			"LAZYDB_DSN=", "LAZYDB_MOUSE=", "LAZYDB_REDUCE_MOTION=")
		cmd.Stderr = os.Stderr
		return cmd
	}
	var help struct {
		Version  string
		Commands []json.RawMessage
	}
	out, err := command("--help", "--json").Output()
	if err != nil {
		return err
	}
	if err := json.Unmarshal(out, &help); err != nil || len(help.Commands) == 0 || help.Version != want {
		return fmt.Errorf("unexpected --help result for %s", want)
	}
	out, err = command("--version").Output()
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(out)) != "lazydb "+want {
		return fmt.Errorf("unexpected --version result for %s: %q", want, out)
	}
	fmt.Printf("lazydb %s on %s/%s, TERM=%q, TERM_PROGRAM=%q, TERM_PROGRAM_VERSION=%q\n",
		help.Version, runtime.GOOS, runtime.GOARCH, os.Getenv("TERM"), os.Getenv("TERM_PROGRAM"), os.Getenv("TERM_PROGRAM_VERSION"))
	const query = "SELECT city, total, NULL FROM orders JOIN customers USING (customer_id) ORDER BY id"
	out, err = command("--demo", "query", query, "--limit", "1", "--json").Output()
	if err != nil {
		return err
	}
	var result struct {
		Rows      [][]any
		Truncated bool
	}
	if err := json.Unmarshal(out, &result); err != nil || !result.Truncated || len(result.Rows) != 1 ||
		!slices.Equal(result.Rows[0], []any{"São Paulo", "92.75", nil}) {
		return fmt.Errorf("unexpected demo query result: %q", out)
	}
	fmt.Println("CLI checks passed. Record terminal checks separately.")
	if interactive {
		cmd := command("--demo")
		cmd.Stdin, cmd.Stdout = os.Stdin, os.Stdout
		return runDemo(cmd, os.Stdout)
	}
	return nil
}

// A mislabeled binary could otherwise run under a compatibility layer.
// The tester still needs to check that the runner itself matches the CPU.
func packageVersion(info *buildinfo.BuildInfo, version string) (string, error) {
	settings := make(map[string]string)
	for _, s := range info.Settings {
		settings[s.Key] = s.Value
	}
	if settings["GOOS"] != runtime.GOOS || settings["GOARCH"] != runtime.GOARCH {
		return "", fmt.Errorf("package target %q/%q does not match runner %s/%s",
			settings["GOOS"], settings["GOARCH"], runtime.GOOS, runtime.GOARCH)
	}
	fmt.Printf("Built with %s, vcs.revision=%q, vcs.modified=%q\n",
		info.GoVersion, settings["vcs.revision"], settings["vcs.modified"])
	// Match cmd/lazydb's fallback for local builds in tagged checkouts.
	if version == "dev" && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version, nil
	}
	return version, nil
}

func runDemo(cmd *exec.Cmd, report io.Writer) error {
	// Windows may deliver a console event to both processes. Keep the
	// runner alive to collect the child's status and clean up its files.
	var interrupt chan os.Signal
	if runtime.GOOS == "windows" {
		interrupt = make(chan os.Signal, 1)
		signal.Notify(interrupt, os.Interrupt)
		defer signal.Stop(interrupt)
	}
	err := cmd.Run()
	select {
	case <-interrupt:
		fmt.Fprintln(report, "Runner received a console interrupt.")
	default:
	}
	if state := cmd.ProcessState; state != nil {
		fmt.Fprintf(report, "Demo PID %d, %s\n", state.Pid(), state)
	}
	return err
}

// Copy just the binary to a fixed path, ignoring archive paths and permissions.
func extract(data []byte, binary, path string) error {
	var source io.Reader
	if strings.HasSuffix(binary, ".exe") {
		archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return err
		}
		file, err := archive.Open(binary)
		if err != nil {
			return err
		}
		defer file.Close()
		source = file
	} else {
		stream, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return err
		}
		defer stream.Close()
		reader := tar.NewReader(stream)
		for {
			header, err := reader.Next()
			if err != nil {
				return fmt.Errorf("reading %s: %w", binary, err)
			}
			if header.Name == binary && header.Typeflag == tar.TypeReg {
				source = reader
				break
			}
		}
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, source)
	return errors.Join(err, out.Close())
}
