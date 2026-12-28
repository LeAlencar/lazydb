//go:build linux || darwin

package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/releasefile"
	"golang.org/x/sys/unix"
)

// Build an inert, dependency-free fixture in a private module. Never run it
// or use the installed lazydb or the running test process as a destination.
func fixtureBinary(t *testing.T, p platform) []byte {
	t.Helper()
	dir := t.TempDir()
	write := func(name, data string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module github.com/lealencar/lazydb/cmd/lazydb\n\ngo 1.26\n")
	write("main.go", "package main\nvar standalone string\nfunc main(){println(standalone)}")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-ldflags=-s -w -X main.standalone="+p.marker(testTag), "-o", "fixture", ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off", "GOPROXY=off", "GOTOOLCHAIN=local")
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture build: %v, %s", err, data)
	}
	data, err := os.ReadFile(filepath.Join(dir, "fixture"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func pack(t *testing.T, binary []byte, edit func(*tar.Header)) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range []string{"LICENSE", "README.md", "config.example.json", "lazydb"} {
		data := []byte("doc")
		if name == "lazydb" {
			data = binary
		}
		h := tar.Header{Name: name, Mode: 0755, Size: int64(len(data)), Typeflag: tar.TypeReg}
		if edit != nil {
			edit(&h)
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := tw.Write(data); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func disposable(t *testing.T) (home, path string, target *installation) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(home, ".local", "bin", "lazydb")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("original"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0750); err != nil {
		t.Fatal(err)
	}
	target = inspect(home, path)
	if target == nil {
		t.Fatal("rejected disposable target")
	}
	return home, path, target
}

func assertOnlyBinary(t *testing.T, path string, want []byte) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, want) {
		t.Fatal("wrong binary contents", err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0750 {
		t.Fatal("mode changed", err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatal("staging or archive files left behind", entries, err)
	}
}

func TestApplyStandalone(t *testing.T) {
	p := platform{runtime.GOOS, runtime.GOARCH}
	image := fixtureBinary(t, p)
	archive := pack(t, image, nil)
	_, path, target := disposable(t)
	f := upstream(p, archive)
	check, err := p.run(t.Context(), "v1.9.0", false, target, f.serve(t))
	if err != nil || !strings.Contains(check.NextStep, "--apply") || len(f.calls) != 1 {
		t.Fatal(check, err)
	}
	assertOnlyBinary(t, path, []byte("original"))
	for _, version := range []string{testTag, "v2.0.0"} {
		f := upstream(p, archive)
		r, err := p.run(t.Context(), version, true, target, f.serve(t))
		if len(f.calls) != 1 || version == testTag && (err != nil || r.Status != "current") || version != testTag && err == nil {
			t.Fatal("current or older release fetched", version, r, err)
		}
		assertOnlyBinary(t, path, []byte("original"))
	}
	for _, digests := range []bool{true, false} {
		f := upstream(p, archive)
		if !digests {
			f.Assets[0].Digest = nil
			f.Assets[1].Digest = nil
		}
		_, path, target := disposable(t)
		r, err := p.run(t.Context(), "v1.9.0", true, target, f.serve(t))
		if err != nil || r.Status != "updated" || len(f.calls) != 3 || f.calls[1] != f.Assets[1].URL || f.calls[2] != f.Assets[0].URL {
			t.Fatal("update failed", r, err, f.calls)
		}
		assertOnlyBinary(t, path, image)
		if info, err := os.Stat(path); err != nil || os.SameFile(target.original, info) {
			t.Fatal("expected atomic replacement", err)
		}
	}
	if _, err := p.unpack(t.Context(), archive, "v9.0.0"); err == nil {
		t.Fatal("mislabeled release accepted")
	}
	for _, corrupt := range [][]byte{archive[:len(archive)-2], append(bytes.Clone(archive), archive...)} {
		if _, err := p.unpack(t.Context(), corrupt, testTag); err == nil {
			t.Fatal("accepted truncated or concatenated archive")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := p.unpack(ctx, archive, testTag); !errors.Is(err, context.Canceled) {
		t.Fatal("unpack ignored cancellation", err)
	}
}

func TestRejectUnsafeArchives(t *testing.T) {
	_, path, target := disposable(t)
	for _, name := range []string{"../lazydb", "/lazydb", "dir/lazydb", "lazydb", "unexpected", "symlink", "hardlink", "pax", "oversize", "not executable", "invalid binary"} {
		t.Run(name, func(t *testing.T) {
			content := []byte("invalid")
			if name == "oversize" {
				content = make([]byte, releasefile.MaxDocument+1)
			}
			archive := pack(t, content, func(h *tar.Header) {
				if h.Name == "lazydb" {
					switch name {
					case "symlink", "hardlink":
						h.Typeflag = tar.TypeSymlink
						if name == "hardlink" {
							h.Typeflag = tar.TypeLink
						}
						h.Size, h.Linkname = 0, "LICENSE"
					case "pax":
						h.PAXRecords = map[string]string{"comment": "extended header"}
					case "oversize":
						h.Name = "README.md"
					case "not executable":
						h.Mode = 0644
					}
				} else if h.Name == "README.md" {
					switch name {
					case "oversize":
						h.Name = "lazydb"
					case "../lazydb", "/lazydb", "dir/lazydb", "lazydb", "unexpected":
						h.Name = name
					}
				}
			})
			f := upstream(linux, archive)
			want := releasefile.ErrArchive
			if name == "invalid binary" {
				want = errBinary
			}
			if _, err := linux.run(t.Context(), "v1.0.0", true, target, f.serve(t)); !errors.Is(err, want) {
				t.Fatal("accepted invalid archive", err)
			}
			assertOnlyBinary(t, path, []byte("original"))
		})
	}
}

func TestInstallationGuards(t *testing.T) {
	home, path, target := disposable(t)
	if inspect(filepath.Join(home, "other"), path) != nil {
		t.Fatal("accepted managed path")
	}
	for _, mode := range []os.FileMode{0500, 0775, 0767, os.ModeSetuid | 0755} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		if inspect(home, path) != nil {
			t.Fatalf("accepted mode %v", mode)
		}
	}
	if err := os.Chmod(path, 0750); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "link")
	if err := os.Link(path, link); err != nil {
		t.Fatal(err)
	}
	if inspect(home, path) != nil {
		t.Fatal("accepted hard link")
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(link, path); err != nil {
		t.Fatal(err)
	}
	if inspect(home, path) != nil || target.replace(t.Context(), []byte("wrong")) == nil {
		t.Fatal("accepted symlink")
	}
	assertOnlyBinary(t, path, []byte("original"))
}

func TestReplacementFailure(t *testing.T) {
	for _, test := range []string{"locked", "replaced", "cancelled"} {
		t.Run(test, func(t *testing.T) {
			home, path, target := disposable(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			want := []byte("original")
			switch test {
			case "locked":
				file, err := os.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				defer file.Close()
				if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
					t.Fatal(err)
				}
			case "replaced":
				if err := os.Rename(path, filepath.Join(home, "old")); err != nil {
					t.Fatal(err)
				}
				want = []byte("someone else's replacement")
				if err := os.WriteFile(path, want, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(path, 0750); err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				cancel()
			}
			err := target.replace(ctx, []byte("new"))
			if err == nil || test == "cancelled" && !errors.Is(err, context.Canceled) || test != "cancelled" && !strings.Contains(err.Error(), "manually") {
				t.Fatal("missing failure or remediation", err)
			}
			assertOnlyBinary(t, path, want)
		})
	}
}
