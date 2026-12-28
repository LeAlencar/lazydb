package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/releasefile"
)

const (
	latestURL    = "https://api.github.com/repos/LeAlencar/lazydb/releases/latest"
	checksums    = "sha256sums.txt"
	maxMetadata  = 1 << 20
	maxChecksums = releasefile.MaxChecksums
	maxArchive   = releasefile.MaxArchive
)

type asset struct {
	Name   string  `json:"name"`
	URL    string  `json:"browser_download_url"`
	State  string  `json:"state"`
	Size   int64   `json:"size"`
	Digest *string `json:"digest"`
}

type release struct {
	tag           string
	archive, sums asset
}

var errMetadata = errors.New("invalid GitHub release metadata or missing platform archive and checksums")

// The API endpoint and browser download paths are fixed. Only an asset may
// redirect, once, to GitHub's HTTPS release storage. Never print signed URLs.
func redirect(req *http.Request, via []*http.Request) error {
	u := req.URL
	if len(via) != 1 || via[0].URL.Host != "github.com" || u.Scheme != "https" ||
		u.Host != "release-assets.githubusercontent.com" || u.User != nil || u.Fragment != "" {
		return errors.New("unexpected release redirect")
	}
	return nil
}

func fetch(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, errMetadata
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("cannot fetch the lazydb release from GitHub over HTTPS")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub release request failed (HTTP %d)", resp.StatusCode)
	}
	if resp.ContentLength > limit || resp.Header.Get("Content-Encoding") != "" {
		return nil, errors.New("unexpected release response size or encoding")
	}
	var data bytes.Buffer
	if resp.ContentLength > 0 {
		data.Grow(int(resp.ContentLength))
	}
	n, err := io.Copy(&data, io.LimitReader(resp.Body, limit+1))
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || n > limit || resp.ContentLength >= 0 && n != resp.ContentLength {
		return nil, errors.New("incomplete or oversized GitHub release response")
	}
	return data.Bytes(), nil
}

// GitHub returns additional fields. Ignore their values, but reject duplicate
// keys and case aliases before encoding/json can silently overwrite a field.
func decodeObject(raw []byte, dst any) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	seen := make(map[string]bool)
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok || seen[name] || strings.Trim(name, "abcdefghijklmnopqrstuvwxyz_0123456789") != "" {
			return false
		}
		seen[name] = true
		var skip json.RawMessage
		if d.Decode(&skip) != nil {
			return false
		}
	}
	return json.Unmarshal(raw, dst) == nil
}

func (p platform) latest(ctx context.Context, client *http.Client) (release, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, err := fetch(ctx, client, latestURL, maxMetadata)
	if err != nil {
		return release{}, err
	}
	var meta struct {
		Tag        string            `json:"tag_name"`
		Draft      *bool             `json:"draft"`
		Prerelease *bool             `json:"prerelease"`
		Assets     []json.RawMessage `json:"assets"`
	}
	if !utf8.Valid(raw) || !decodeObject(raw, &meta) || !stable(meta.Tag) ||
		meta.Draft == nil || *meta.Draft || meta.Prerelease == nil || *meta.Prerelease {
		return release{}, errMetadata
	}
	r := release{tag: meta.Tag}
	seen := make(map[string]bool)
	for _, raw := range meta.Assets {
		var a asset
		if !decodeObject(raw, &a) || a.Name == "" || seen[a.Name] {
			return release{}, errMetadata
		}
		seen[a.Name] = true
		switch a.Name {
		case checksums:
			if a.Size > maxChecksums {
				return release{}, errMetadata
			}
			r.sums = a
		case p.archive(meta.Tag):
			r.archive = a
		default:
			continue
		}
		if a.State != "uploaded" || a.Size <= 0 || a.Size > maxArchive ||
			a.URL != releases+"/download/"+meta.Tag+"/"+a.Name ||
			a.Digest != nil && (!strings.HasPrefix(*a.Digest, "sha256:") || !validHash((*a.Digest)[7:])) {
			return release{}, errMetadata
		}
	}
	if r.archive.Name == "" || r.sums.Name == "" {
		return release{}, errMetadata
	}
	return r, nil
}

func validHash(s string) bool {
	if len(s) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func (a asset) read(ctx context.Context, client *http.Client, expected string) ([]byte, error) {
	data, err := fetch(ctx, client, a.URL, a.Size)
	if err != nil {
		return nil, err
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(data))
	if int64(len(data)) != a.Size || a.Digest != nil && !strings.EqualFold(*a.Digest, "sha256:"+sum) ||
		expected != "" && !strings.EqualFold(expected, sum) {
		return nil, errors.New("GitHub release size or SHA-256 verification failed for " + a.Name)
	}
	return data, nil
}

func (r release) download(ctx context.Context, client *http.Client) ([]byte, error) {
	sums, err := r.sums.read(ctx, client, "")
	if err != nil {
		return nil, err
	}
	sum, err := r.checksum(string(sums))
	if err != nil {
		return nil, err
	}
	return r.archive.read(ctx, client, sum)
}

// Match the six lines produced by make dist. Never take a path from the file.
func (r release) checksum(sums string) (string, error) {
	remaining := make(map[string]bool)
	for _, os := range []string{"linux", "darwin", "windows"} {
		for _, arch := range []string{"amd64", "arm64"} {
			remaining[platform{os, arch}.archive(r.tag)] = true
		}
	}
	invalid := errors.New("invalid or ambiguous sha256sums.txt in the lazydb release")
	var expected string
	for line := range strings.SplitSeq(strings.TrimSuffix(sums, "\n"), "\n") {
		sum, name, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "  ")
		if !ok || !remaining[name] || !validHash(sum) {
			return "", invalid
		}
		delete(remaining, name)
		if name == r.archive.Name {
			expected = sum
		}
	}
	if len(remaining) != 0 || expected == "" {
		return "", invalid
	}
	return expected, nil
}
