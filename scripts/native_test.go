package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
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
