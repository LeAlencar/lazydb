package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

const testTag = "v1.10.0"

var linux = platform{"linux", "amd64"}

// A fake transport exercises the real URL, redirect and response checks
// without opening a socket or providing a configurable production endpoint.
type fakeTransport func(*http.Request) *http.Response

func (f fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r), nil
}

func response(data []byte) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data)), Header: make(http.Header)}
}

type fixture struct {
	Tag        string  `json:"tag_name"`
	Draft      bool    `json:"draft"`
	Prerelease bool    `json:"prerelease"`
	Assets     []asset `json:"assets"`
	files      map[string][]byte
	calls      []string
}

func upstream(p platform, archive []byte) *fixture {
	f := &fixture{Tag: testTag, files: make(map[string][]byte)}
	var sums strings.Builder
	for _, system := range []string{"linux", "darwin", "windows"} {
		for _, arch := range []string{"amd64", "arm64"} {
			fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(archive), platform{system, arch}.archive(testTag))
		}
	}
	for _, name := range []string{p.archive(testTag), checksums} {
		data := archive
		if name == checksums {
			data = []byte(sums.String())
		}
		url := releases + "/download/" + testTag + "/" + name
		f.Assets = append(f.Assets, asset{name, url, "uploaded", int64(len(data)), new(fmt.Sprintf("sha256:%x", sha256.Sum256(data)))})
		f.files[url] = data
	}
	return f
}

func (f *fixture) serve(t *testing.T) fakeTransport {
	t.Helper()
	return func(req *http.Request) *http.Response {
		url := req.URL.String()
		f.calls = append(f.calls, url)
		deadline, ok := req.Context().Deadline()
		if !ok || time.Until(deadline) > 2*time.Minute || req.Method != "GET" || req.Header.Get("Authorization") != "" {
			t.Fatal("unexpected release request")
		}
		if url == latestURL {
			if time.Until(deadline) > 15*time.Second {
				t.Fatal("unbounded metadata lookup")
			}
			raw, err := json.Marshal(f)
			if err != nil {
				t.Fatal(err)
			}
			return response(raw)
		}
		if data, ok := f.files[url]; ok {
			return response(data)
		}
		t.Fatal("unexpected request", url)
		return nil
	}
}

func TestCheckOnly(t *testing.T) {
	for _, system := range []string{"linux", "darwin", "windows"} {
		for _, arch := range []string{"amd64", "arm64"} {
			p := platform{system, arch}
			f := upstream(p, []byte("archive"))
			result, err := p.run(t.Context(), "v1.9.9", false, nil, f.serve(t))
			if err != nil || result.Status != "available" || result.Asset != p.archive(testTag) || len(f.calls) != 1 || !strings.Contains(result.NextStep, "manually") {
				t.Fatal(result, f.calls, err)
			}
			if _, err := p.run(t.Context(), "v1.9.9", true, nil, f.serve(t)); err == nil || len(f.calls) != 1 {
				t.Fatal("attempted managed or unsupported replacement")
			}
		}
	}
	f := upstream(linux, []byte("archive"))
	if r, err := linux.run(t.Context(), testTag, false, nil, f.serve(t)); err != nil || r.Status != "current" || len(f.calls) != 1 {
		t.Fatal(r, err)
	}
	if _, err := linux.run(t.Context(), "v2.0.0", false, nil, f.serve(t)); err == nil || !strings.Contains(err.Error(), "downgrade") || len(f.calls) != 2 {
		t.Fatal("allowed older release", err)
	}
	for _, v := range []string{"dev", "v1.2.3", "v1.0.0-beta", "v1.2.3+dirty"} {
		if _, err := Run(t.Context(), v, true); err == nil || !strings.Contains(err.Error(), "standalone") {
			t.Fatal("accepted an unpackaged executable")
		}
	}
}

func TestRejectMetadata(t *testing.T) {
	for name, change := range map[string]func(*fixture){
		"prerelease":          func(f *fixture) { f.Prerelease = true },
		"draft":               func(f *fixture) { f.Draft = true },
		"missing sums":        func(f *fixture) { f.Assets = f.Assets[:1] },
		"duplicate":           func(f *fixture) { f.Assets = append(f.Assets, f.Assets[0]) },
		"other platform":      func(f *fixture) { f.Assets[0].Name = "lazydb_v1.10.0_linux_arm64.tar.gz" },
		"wrong tag":           func(f *fixture) { f.Assets[0].URL = strings.Replace(f.Assets[0].URL, testTag, "v1.9.0", 1) },
		"alternate URL":       func(f *fixture) { f.Assets[1].URL = "https://github.com/other/repo/" + checksums },
		"not uploaded":        func(f *fixture) { f.Assets[0].State = "starter" },
		"oversize":            func(f *fixture) { f.Assets[0].Size = maxArchive + 1 },
		"empty":               func(f *fixture) { f.Assets[0].Size = 0 },
		"oversized checksums": func(f *fixture) { f.Assets[1].Size = maxChecksums + 1 },
		"unknown digest":      func(f *fixture) { f.Assets[0].Digest = new("sha512:1234") },
		"malformed digest":    func(f *fixture) { f.Assets[1].Digest = new("sha256:" + strings.Repeat("z", 64)) },
	} {
		t.Run(name, func(t *testing.T) {
			f := upstream(linux, []byte("data"))
			change(f)
			if _, err := linux.run(t.Context(), "v1.0.0", false, nil, f.serve(t)); !errors.Is(err, errMetadata) || len(f.calls) != 1 {
				t.Fatal("accepted invalid metadata", err)
			}
		})
	}
	for _, tag := range []string{"", "dev", "1.2.3", "v1", "v1.2", "v01.2.3", "v1.2.3+build", "v1.2.3-rc.1", "v1.2.3/..", "v1.2.3\n"} {
		if stable(tag) {
			t.Fatal("accepted unstable tag", tag)
		}
	}
	raw, _ := json.Marshal(upstream(linux, []byte("data")))
	for _, invalid := range []string{
		string(raw) + "{}", strings.Replace(string(raw), `"draft":false`, `"draft":null`, 1),
		strings.Replace(string(raw), `"draft":false`, `"draft":true,"draft":false`, 1),
		strings.Replace(string(raw), `"size":`, `"SIZE":0,"size":`, 1),
	} {
		tr := fakeTransport(func(*http.Request) *http.Response { return response([]byte(invalid)) })
		if _, err := linux.run(t.Context(), "v1.0.0", false, nil, tr); !errors.Is(err, errMetadata) {
			t.Fatal("accepted ambiguous JSON", err)
		}
	}
}

func TestHTTPBounds(t *testing.T) {
	const storage = "https://release-assets.githubusercontent.com/file?secret"
	for _, tc := range []struct {
		start, location string
		hops            int
		ok              bool
	}{
		{latestURL, storage, 1, false},
		{releases, "http://release-assets.githubusercontent.com/file", 1, false},
		{releases, "https://release-assets.githubusercontent.com.other.invalid/", 1, false},
		{releases, "https://release-assets.githubusercontent.com:444/", 1, false},
		{releases, "https://secret@release-assets.githubusercontent.com/file", 1, false},
		{releases, storage, 2, false},
		{releases, storage, 1, true},
	} {
		calls := 0
		tr := fakeTransport(func(req *http.Request) *http.Response {
			calls++
			if calls > tc.hops {
				return response([]byte("OK"))
			}
			r := response(nil)
			r.StatusCode = 302
			r.Header.Set("Location", tc.location)
			return r
		})
		data, err := fetch(t.Context(), &http.Client{Transport: tr, CheckRedirect: redirect}, tc.start, 100)
		if tc.ok && (err != nil || string(data) != "OK") || !tc.ok && (err == nil || strings.Contains(err.Error(), "secret") || calls != tc.hops) {
			t.Fatal(tc, err, calls)
		}
	}
	for _, status := range []int{200, 403, 404, 500} {
		tr := fakeTransport(func(*http.Request) *http.Response {
			r := response([]byte("secret"))
			r.ContentLength = -1
			r.StatusCode = status
			return r
		})
		if _, err := fetch(t.Context(), &http.Client{Transport: tr}, latestURL, 4); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("unbounded response or upstream error leaked", err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	tr := fakeTransport(func(req *http.Request) *http.Response {
		cancel()
		if req.Context().Err() == nil {
			t.Fatal("request ignored cancellation")
		}
		return response(nil)
	})
	if _, err := linux.run(ctx, "v1.0.0", false, nil, tr); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestVerification(t *testing.T) {
	for name, change := range map[string]func(*fixture){
		"manifest digest":   func(f *fixture) { f.Assets[1].Digest = f.Assets[0].Digest },
		"archive digest":    func(f *fixture) { f.Assets[0].Digest = f.Assets[1].Digest },
		"manifest mismatch": func(f *fixture) { f.Assets[0].Digest = nil; f.files[f.Assets[0].URL] = []byte("evil") },
		"truncated":         func(f *fixture) { f.Assets[0].Size++ },
		"duplicate checksum": func(f *fixture) {
			f.Assets[1].Digest = nil
			data := f.files[f.Assets[1].URL]
			f.files[f.Assets[1].URL] = bytes.Replace(data, []byte("arm64"), []byte("amd64"), 1)
		},
		"missing checksum": func(f *fixture) { f.Assets[1].Digest = nil; f.files[f.Assets[1].URL][66] = 'X' },
	} {
		t.Run(name, func(t *testing.T) {
			f := upstream(linux, []byte("good"))
			change(f)
			client := &http.Client{Transport: f.serve(t)}
			r, err := linux.latest(t.Context(), client)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			if _, err = r.download(ctx, client); err == nil {
				t.Fatal("accepted corrupted release")
			}
		})
	}
}
