package cli

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"runtime"
	"slices"

	"github.com/lealencar/lazydb/internal/privatefile"
)

// The retry file carries the same receipts as stdout. Ordinary batches
// keep their original mask digest. Delivery also binds the inputs of each
// retryable target with a private key kept separately from the manifest.
type batchManifest struct {
	Version     int               `json:"version"`
	MaskDigest  string            `json:"mask_digest"`
	RetryScopes map[string][]byte `json:"retry_scopes,omitempty"`
	batchResult
}

const maxBatchManifestBytes = 16 << 20

func batchMaskDigest(masks []string) string {
	data, _ := json.Marshal(masks)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (r *batchResult) writeManifest(file *os.File, masks []string, jobs []batchJob) error {
	m := batchManifest{Version: 1, MaskDigest: batchMaskDigest(masks), batchResult: *r}
	if r.Deliver {
		m.RetryScopes = make(map[string][]byte)
		for i, item := range r.Targets {
			if item.Status == "failed" || item.Status == "cancelled" {
				m.RetryScopes[item.Profile] = jobs[i].retryScope
			}
		}
	}
	err := json.NewEncoder(file).Encode(m)
	return errors.Join(err, file.Close())
}

// Bind the reviewed SQL and typed values in marker order. Include the saved
// profile, never its resolved credentials. A retry can supply a previously
// missing environment variable without changing the reviewed selection.
func (o options) checkDeliveryRetry(t *boundReport, r *batchResult, jobs []batchJob, prior *batchManifest) error {
	key, err := privatefile.Key("batch-deliver.key", prior == nil)
	if err != nil {
		return errors.New("cannot access the private batch delivery retry key beside config.json")
	}
	for i, item := range r.Targets {
		if item.Status == "skipped" {
			continue
		}
		job := &jobs[i]
		job.retryScope = receiptTag(key, "batch-deliver", item.Client, job.profile, t.Name, t.SourceHash(),
			t.args, o.outputFormats, o.limit, job.mask.Labels(), o.deliveryMasks, job.theme.SourceHash())
		if job.retryScope == nil || prior != nil && !hmac.Equal(prior.RetryScopes[item.Profile], job.retryScope) {
			return errors.New("retry requires the original delivery profile, template, parameters, formats, limit, masks and theme")
		}
	}
	return nil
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
func (r *batchResult) filterRetry(m *batchManifest, masks []string) error {
	if r.Deliver != m.Deliver || !m.Deliver && len(m.RetryScopes) != 0 {
		return errors.New("use a manifest from the same batch command for --retry-failed")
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
		success := item.Receipt != nil && item.Delivery == nil && item.ReceiptPath == ""
		if m.Deliver {
			d := item.Delivery
			success = item.Receipt == nil && item.ReceiptPath != "" && d != nil && d.Verified && !d.Truncated && d.Metadata.Completeness == "complete"
		}
		empty := item.batchOutput == (batchOutput{})
		switch {
		case item.Status == "succeeded" && success && item.ErrorCode == "":
			succeeded++
		case (item.Status == "failed" || item.Status == "cancelled") && empty && item.ErrorCode != "":
			failed++
		case item.Status == "skipped" && empty && item.ErrorCode == "":
		default:
			return errors.New("invalid batch manifest status")
		}
		prior[item.Profile] = item
	}
	if succeeded != m.Succeeded || failed != m.Failed || m.Deliver && len(m.RetryScopes) != failed {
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
