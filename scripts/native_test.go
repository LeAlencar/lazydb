package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"debug/buildinfo"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

// Exercise both containers without running a foreign binary.
func TestNativeArchiveFormats(t *testing.T) {
	const payload = "packaged binary"
	var unix, windows bytes.Buffer
	stream := gzip.NewWriter(&unix)
	tarball := tar.NewWriter(stream)
	if err := tarball.WriteHeader(&tar.Header{Name: "lazydb", Size: int64(len(payload))}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(tarball, payload); err != nil {
		t.Fatal(err)
	}
	if err := tarball.Close(); err != nil {
		t.Fatal(err)
	}
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}

	archive := zip.NewWriter(&windows)
	member, err := archive.Create("lazydb.exe")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(member, payload); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}

	for name, data := range map[string][]byte{"lazydb": unix.Bytes(), "lazydb.exe": windows.Bytes()} {
		path := filepath.Join(t.TempDir(), name)
		if err := extract(data, name, path); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != payload {
			t.Fatalf("%s: extracted %q, %v", name, got, err)
		}
	}
}

func TestNativeRejectsWrongChecksum(t *testing.T) {
	dir := t.TempDir()
	ext := ".tar.gz"
	if runtime.GOOS == "windows" {
		ext = ".zip"
	}
	name := fmt.Sprintf("lazydb_dev_%s_%s%s", runtime.GOOS, runtime.GOARCH, ext)
	if err := os.WriteFile(filepath.Join(dir, name), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sha256sums.txt"), []byte("bad  "+name+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := check(dir, "dev", false); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("expected checksum failure, got %v", err)
	}
}

func TestNativePackageVersion(t *testing.T) {
	info := &buildinfo.BuildInfo{Settings: []debug.BuildSetting{
		{Key: "GOOS", Value: runtime.GOOS},
		{Key: "GOARCH", Value: runtime.GOARCH},
	}}
	for _, tc := range []struct{ archive, module, want string }{
		{"dev", "", "dev"},
		{"dev", "(devel)", "dev"},
		{"dev", "v0.3.1-0.local", "v0.3.1-0.local"},
		{"v0.3.0", "v0.2.0", "v0.3.0"},
	} {
		info.Main.Version = tc.module
		if got, err := packageVersion(info, tc.archive); err != nil || got != tc.want {
			t.Errorf("archive %q, module %q: got %q, %v, want %q", tc.archive, tc.module, got, err, tc.want)
		}
	}
	for i, setting := range info.Settings {
		for _, value := range []string{"", "other"} {
			info.Settings[i].Value = value
			if _, err := packageVersion(info, "dev"); err == nil || !strings.Contains(err.Error(), "package target") {
				t.Errorf("accepted %s=%q: %v", setting.Key, value, err)
			}
		}
		info.Settings[i] = setting
	}
}

func TestNativeDemoStatus(t *testing.T) {
	// Run this test as the child so the status check needs no shell or TTY.
	switch os.Getenv("LAZYDB_NATIVE_TEST_CHILD") {
	case "success":
		return
	case "failure":
		os.Exit(17)
	}
	for mode, code := range map[string]int{"success": 0, "failure": 17} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestNativeDemoStatus$")
		cmd.Env = append(os.Environ(), "LAZYDB_NATIVE_TEST_CHILD="+mode)
		var report bytes.Buffer
		err := runDemo(cmd, &report)
		if cmd.ProcessState == nil || (err == nil) != (code == 0) {
			t.Fatalf("%s: got %v, expected exit status %d", mode, err, code)
		}
		want := fmt.Sprintf("Demo PID %d, exit status %d", cmd.Process.Pid, code)
		if !strings.Contains(report.String(), want) {
			t.Errorf("%s: got %q, want %q", mode, report.String(), want)
		}
	}
}
