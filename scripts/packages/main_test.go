package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const testTag = "v12.3.40"
const baseURL = "https://github.com/LeAlencar/lazydb/releases/download/v12.3.40/lazydb_v12.3.40_"

type member struct {
	name, data string
	mode       fs.FileMode
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func archive(t *testing.T, target string, edit func([]member)) []byte {
	t.Helper()
	exe := "lazydb"
	windows := strings.HasPrefix(target, "windows")
	if windows {
		exe += ".exe"
	}
	members := []member{
		{"LICENSE", "example license", 0644}, {"README.md", "example", 0644},
		{"config.example.json", "{}", 0644},
		{exe, "inert:lazydb-standalone/" + testTag + "/" + strings.ReplaceAll(target, "_", "-") + "/", 0755},
	}
	if edit != nil {
		edit(members)
	}
	var buf bytes.Buffer
	if windows {
		zw := zip.NewWriter(&buf)
		for _, m := range members {
			h := zip.FileHeader{Name: m.name}
			h.SetMode(m.mode)
			w, err := zw.CreateHeader(&h)
			must(t, err)
			_, err = w.Write([]byte(m.data))
			must(t, err)
		}
		must(t, zw.Close())
	} else {
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		for _, m := range members {
			must(t, tw.WriteHeader(&tar.Header{Name: m.name, Mode: int64(m.mode), Size: int64(len(m.data))}))
			_, err := tw.Write([]byte(m.data))
			must(t, err)
		}
		must(t, tw.Close())
		must(t, gz.Close())
	}
	return buf.Bytes()
}

type fixture struct {
	paths, lines []string
	hash         map[string]string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	dir := t.TempDir()
	f := fixture{hash: make(map[string]string)}
	for _, target := range []string{"linux_amd64", "linux_arm64", "darwin_amd64", "darwin_arm64", "windows_amd64", "windows_arm64"} {
		suffix := target + ".tar.gz"
		if strings.HasPrefix(target, "windows") {
			suffix = target + ".zip"
		}
		data := archive(t, target, nil)
		name := "lazydb_v12.3.40_" + suffix
		path := filepath.Join(dir, name)
		must(t, os.WriteFile(path, data, 0600))
		f.paths = append(f.paths, path)
		f.hash[suffix] = fmt.Sprintf("%x", sha256.Sum256(data))
		f.lines = append(f.lines, f.hash[suffix]+"  "+name)
	}
	return f
}

func (f fixture) run(t *testing.T, tag, out string) error {
	t.Helper()
	sums := filepath.Join(t.TempDir(), "sha256sums.txt")
	must(t, os.WriteFile(sums, []byte(strings.Join(f.lines, "\n")+"\n"), 0600))
	return generate(tag, sums, out, f.paths)
}

func outputs(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := make(map[string]string)
	must(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, err := filepath.Rel(dir, path)
		must(t, err)
		b, err := os.ReadFile(path)
		must(t, err)
		files[filepath.ToSlash(name)] = string(b)
		return nil
	}))
	return files
}

func contains(t *testing.T, text string, pieces ...string) {
	t.Helper()
	for _, piece := range pieces {
		if !strings.Contains(text, piece) {
			t.Errorf("missing %q in\n%s", piece, text)
		}
	}
}

func TestGenerate(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	out := filepath.Join(dir, "packages")
	must(t, f.run(t, testTag, out))
	got := outputs(t, out)
	if len(got) != 6 {
		t.Fatalf("got %d files, want 6", len(got))
	}
	slices.Reverse(f.paths)
	f.lines = append(f.lines[1:], f.lines[0])
	for i, line := range f.lines {
		f.lines[i] = strings.ToUpper(line[:64]) + line[64:] + "\r"
	}
	again := filepath.Join(dir, "again")
	must(t, f.run(t, testTag, again))
	if !maps.Equal(got, outputs(t, again)) {
		t.Fatal("output changed with archive order, checksum order, case or line endings")
	}
	if err := f.run(t, testTag, out); err == nil || !maps.Equal(got, outputs(t, out)) {
		t.Fatal("did not preserve existing output")
	}

	brew := got["homebrew/Formula/lazydb.rb"]
	contains(t, brew, "class Lazydb < Formula", `version "12.3.40"`, `bin.install "lazydb"`, `assert_equal "lazydb v12.3.40"`)
	for os, block := range map[string]string{"darwin": "on_macos", "linux": "on_linux"} {
		_, section, ok := strings.Cut(brew, block+" do\n")
		if !ok {
			t.Fatal("missing", block)
		}
		section, _, _ = strings.Cut(section, "\n  end")
		for _, cpu := range []struct{ arch, block, requirement string }{{"amd64", "on_intel", "x86_64"}, {"arm64", "on_arm", "arm64"}} {
			suffix := os + "_" + cpu.arch + ".tar.gz"
			contains(t, section, fmt.Sprintf("%s do\n      url %q\n      sha256 %q\n\n      depends_on arch: :%s",
				cpu.block, baseURL+suffix, f.hash[suffix], cpu.requirement))
		}
	}
	aur := got["aur/lazydb-bin/PKGBUILD"]
	contains(t, aur, "pkgname=lazydb-bin", "pkgver=12.3.40", "arch=('x86_64' 'aarch64')",
		`install -Dm755 "$srcdir/lazydb" "$pkgdir/usr/bin/lazydb"`,
		`install -Dm644 "$srcdir/LICENSE" "$pkgdir/usr/share/licenses/$pkgname/LICENSE"`)
	for arch, cpu := range map[string]string{"amd64": "x86_64", "arm64": "aarch64"} {
		suffix := "linux_" + arch + ".tar.gz"
		contains(t, aur, "source_"+cpu+"=('"+baseURL+suffix+"')", "sha256sums_"+cpu+"=('"+f.hash[suffix]+"')")
	}

	var scoop struct {
		Version, Bin string
		Architecture map[string]struct{ URL, Hash string }
	}
	must(t, json.Unmarshal([]byte(got["scoop/bucket/lazydb.json"]), &scoop))
	if scoop.Bin != "lazydb.exe" || scoop.Version != "12.3.40" || len(scoop.Architecture) != 2 {
		t.Fatalf("wrong Scoop manifest: %+v", scoop)
	}
	const winget = "winget/manifests/l/LeAlencar/lazydb/12.3.40/LeAlencar.lazydb"
	for suffix, kind := range map[string]string{"": "version", ".installer": "installer", ".locale.en-US": "defaultLocale"} {
		contains(t, got[winget+suffix+".yaml"], "PackageIdentifier: LeAlencar.lazydb\nPackageVersion: 12.3.40\n",
			"ManifestType: "+kind+"\nManifestVersion: 1.28.0\n")
	}
	contains(t, got[winget+".yaml"], "DefaultLocale: en-US")
	contains(t, got[winget+".locale.en-US.yaml"], "PackageLocale: en-US", "/blob/v12.3.40/LICENSE")
	installer := got[winget+".installer.yaml"]
	contains(t, installer, "InstallerType: zip\nNestedInstallerType: portable\nNestedInstallerFiles:\n  - RelativeFilePath: lazydb.exe\n    PortableCommandAlias: lazydb\n")
	for _, cpu := range []struct{ arch, scoop, winget string }{{"amd64", "64bit", "x64"}, {"arm64", "arm64", "arm64"}} {
		suffix := "windows_" + cpu.arch + ".zip"
		if a := scoop.Architecture[cpu.scoop]; a.URL != baseURL+suffix || a.Hash != f.hash[suffix] {
			t.Errorf("wrong Scoop target %s: %+v", cpu.scoop, a)
		}
		contains(t, installer, "  - Architecture: "+cpu.winget+"\n    InstallerUrl: "+baseURL+suffix+"\n    InstallerSha256: \""+strings.ToUpper(f.hash[suffix])+"\"\n")
	}
}

func TestRejectInputs(t *testing.T) {
	f := newFixture(t)
	first := f.lines[0]
	bad := func(line string) []string { return append([]string{line}, f.lines[1:]...) }
	for _, tag := range []string{"", "dev", "12.3.40", "v01.2.3", "v1.2", "v1.2.3-rc1", "v1.2.3+build", "v1.2.3\n", "v1.2.3/../file"} {
		if err := generate(tag, "", "", nil); err == nil || !strings.Contains(err.Error(), "stable") {
			t.Errorf("accepted invalid tag %q: %v", tag, err)
		}
	}
	for _, tc := range []struct {
		name, want   string
		paths, lines []string
	}{
		{"missing archive", "missing archive", f.paths[1:], f.lines},
		{"duplicate archive", "duplicate archive", append(slices.Clone(f.paths), f.paths[0]), f.lines},
		{"unsupported arch", "unsupported archive", []string{"lazydb_v12.3.40_linux_386.tar.gz"}, f.lines},
		{"wrong extension", "unsupported archive", []string{"lazydb_v12.3.40_windows_arm64.tar.gz"}, f.lines},
		{"wrong tag", "unsupported archive", []string{"lazydb_v12.3.4_linux_amd64.tar.gz"}, f.lines},
		{"missing checksum", "missing checksum", f.paths, f.lines[1:]},
		{"duplicate checksum", "duplicate checksum entry", f.paths, append(slices.Clone(f.lines), first)},
		{"conflicting checksum", "duplicate checksum entry", f.paths, append(slices.Clone(f.lines), strings.Repeat("1", 64)+first[64:])},
		{"reused hash", "duplicate SHA-256", f.paths, bad(f.lines[1][:64] + first[64:])},
		{"checksum mismatch", "SHA-256 mismatch", f.paths, bad(strings.Repeat("0", 64) + first[64:])},
		{"nonhex", "invalid SHA-256", f.paths, bad("g" + first[1:])},
		{"short hash", "expected SHA-256", f.paths, bad(first[1:])},
		{"bad separator", "expected SHA-256", f.paths, bad(first[:64] + " *" + first[66:])},
		{"foreign OS", "unsupported checksum entry", f.paths, bad(strings.Replace(first, "linux", "freebsd", 1))},
		{"directory in sums", "unsupported checksum entry", f.paths, bad(first[:66] + "../" + first[66:])},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "out")
			input := fixture{paths: tc.paths, lines: tc.lines}
			if err := input.run(t, testTag, out); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want error containing %q", err, tc.want)
			}
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Fatal("created output for invalid input")
			}
		})
	}
}

func TestRejectArchiveDespiteMatchingHash(t *testing.T) {
	for _, tc := range []struct {
		name   string
		index  int
		target string
		edit   func([]member)
	}{
		{"nested executable", 0, "linux_amd64", func(m []member) { m[3].name = "bin/lazydb" }},
		{"not executable", 0, "linux_amd64", func(m []member) { m[3].mode = 0644 }},
		{"wrong target", 0, "linux_arm64", func(m []member) { m[0].data = "swapped arch" }},
		{"wrong OS", 2, "linux_amd64", func(m []member) { m[0].data = "swapped OS" }},
		{"wrong tag", 4, "windows_amd64", func(m []member) { m[3].data = strings.ReplaceAll(m[3].data, testTag, "v1.0.0") }},
		{"wrong Windows name", 4, "windows_amd64", func(m []member) { m[3].name = "lazydb" }},
		{"duplicate ZIP entry", 4, "windows_amd64", func(m []member) { m[1].name = "LICENSE" }},
		{"link", 4, "windows_amd64", func(m []member) { m[3].mode = fs.ModeSymlink }},
		{"unexpected path", 4, "windows_amd64", func(m []member) { m[1].name = "../README.md" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			data := archive(t, tc.target, tc.edit)
			path := f.paths[tc.index]
			must(t, os.WriteFile(path, data, 0600))
			f.lines[tc.index] = fmt.Sprintf("%x  %s", sha256.Sum256(data), filepath.Base(path))
			out := filepath.Join(t.TempDir(), "out")
			if err := f.run(t, testTag, out); err == nil || !strings.Contains(err.Error(), filepath.Base(path)) {
				t.Fatalf("expected archive error for %s, got %v", path, err)
			}
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Fatal("created output for invalid archive")
			}
		})
	}
}
