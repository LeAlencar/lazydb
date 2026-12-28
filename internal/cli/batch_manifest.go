package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"runtime"
	"slices"
)

// The retry file carries the same public receipts as stdout. The extra
// digest prevents accidentally dropping a preset or command-line mask. It
// never covers SQL, parameter values or any part of a connection.
type batchManifest struct {
	Version    int    `json:"version"`
	MaskDigest string `json:"mask_digest"`
	batchResult
}

const maxBatchManifestBytes = 16 << 20

func batchMaskDigest(masks []string) string {
	data, _ := json.Marshal(masks)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (r *batchResult) writeManifest(file *os.File, masks []string) error {
	m := batchManifest{Version: 1, MaskDigest: batchMaskDigest(masks), batchResult: *r}
	err := json.NewEncoder(file).Encode(m)
	return errors.Join(err, file.Close())
}

func readBatchManifest(path string) (*batchManifest, error) {
	invalid := errors.New("--retry-failed requires a private, unmodified batch manifest")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBatchManifestBytes ||
		runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return nil, invalid
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, invalid
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		return nil, invalid
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBatchManifestBytes+1))
	var m batchManifest
	if err != nil || len(raw) > maxBatchManifestBytes || json.Unmarshal(raw, &m) != nil || m.Version != 1 ||
		m.DryRun || len(m.Targets) == 0 || len(m.Targets) > maxBatchTargets {
		return nil, invalid
	}
	// Accept only the writer's encoding. In particular, duplicate or
	// case-folded identity and status keys cannot change the retry set.
	encoded, err := json.Marshal(m)
	if err != nil || !bytes.Equal(bytes.TrimSpace(raw), encoded) {
		return nil, invalid
	}
	return &m, nil
}

// A manifest can only narrow the operator's explicit selection. Never load
// a profile, template, parameter or output path from a previous receipt.
func (r *batchResult) filterRetry(path string, masks []string) error {
	m, err := readBatchManifest(path)
	if err != nil {
		return err
	}
	if r.RequireComplete != m.RequireComplete {
		return errors.New("repeat the original --require-complete setting for --retry-failed")
	}
	if r.Report != m.Report || r.Preset != m.Preset || r.Limit != m.Limit ||
		!slices.Equal(r.Formats, m.Formats) || m.MaskDigest != batchMaskDigest(masks) {
		return errors.New("repeat the original report, preset, formats, limit and masks for --retry-failed")
	}
	prior := make(map[string]batchItem)
	var succeeded, failed int
	for _, item := range m.Targets {
		if _, seen := prior[item.Profile]; seen {
			return errors.New("duplicate profile in batch manifest")
		}
		switch {
		case item.Status == "succeeded" && item.Receipt != nil && item.ErrorCode == "":
			succeeded++
		case (item.Status == "failed" || item.Status == "cancelled") && item.Receipt == nil && item.ErrorCode != "":
			failed++
		case item.Status == "skipped" && item.Receipt == nil && item.ErrorCode == "":
		default:
			return errors.New("invalid batch manifest status")
		}
		prior[item.Profile] = item
	}
	if succeeded != m.Succeeded || failed != m.Failed {
		return errors.New("inconsistent batch manifest counts")
	}
	var retry bool
	for i, item := range r.Targets {
		old, ok := prior[item.Profile]
		if !ok || old.Client != item.Client || old.Production != item.Production {
			return errors.New("retry requires the same saved profiles, client ownership and production settings")
		}
		if old.Status == "failed" || old.Status == "cancelled" {
			retry = true
		} else {
			r.Targets[i].Status = "skipped"
		}
	}
	if !retry {
		return errors.New("no selected targets failed or were cancelled")
	}
	return nil
}
