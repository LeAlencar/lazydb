package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/testutil"
)

func TestSmallReportDelivery(t *testing.T) {
	const rows = 513
	dir := testutil.RealTempDir(t)
	r, _, err := deliver(t.Context(), dir, rows)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkDelivery(t.Context(), dir, rows, r); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := checkDelivery(ctx, dir, rows, r); !errors.Is(err, context.Canceled) {
		t.Fatal("ZIP scan ignored cancellation", err)
	}
	for _, tc := range []struct {
		name string
		edit func(*export.DeliveryReceipt)
	}{
		{"unverified", func(r *export.DeliveryReceipt) { r.Verified = false }},
		{"incomplete", func(r *export.DeliveryReceipt) { r.Metadata.Completeness = "incomplete" }},
		{"wrong count", func(r *export.DeliveryReceipt) { r.RowCount-- }},
		{"wrong mask", func(r *export.DeliveryReceipt) { r.Metadata.MaskedColumns = []int{1} }},
		{"ZIP digest", func(r *export.DeliveryReceipt) { r.SHA256 = "" }},
		{"CSV digest", func(r *export.DeliveryReceipt) { r.Files[0].SHA256 = "" }},
		{"HTML digest", func(r *export.DeliveryReceipt) { r.Files[1].SHA256 = "" }},
		{"summary digest", func(r *export.DeliveryReceipt) { r.Summary.SHA256 = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := r
			bad.Files = slices.Clone(r.Files)
			tc.edit(&bad)
			if err := checkDelivery(t.Context(), dir, rows, bad); err == nil {
				t.Fatal("accepted invalid receipt")
			}
		})
	}

	// Recompute the outer digest so damage has to be caught inside the ZIP.
	for _, name := range []string{"summary.txt", "inventory.json"} {
		t.Run(name, func(t *testing.T) {
			bad := replaceDeliveryText(t, r, name)
			err := checkDelivery(t.Context(), filepath.Dir(bad.ZIP), rows, bad)
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Fatal("missed incorrect ZIP metadata", err)
			}
		})
	}
	if err := os.WriteFile(filepath.Join(dir, ".lazydb-leftover.csv"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkDelivery(t.Context(), dir, rows, r); err == nil {
		t.Fatal("accepted leftover staging file")
	}
}

func replaceDeliveryText(t *testing.T, r export.DeliveryReceipt, name string) export.DeliveryReceipt {
	t.Helper()
	src, err := zip.OpenReader(r.ZIP)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	r.ZIP = filepath.Join(t.TempDir(), "delivery.zip")
	f, err := os.Create(r.ZIP)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	digest := sha256.New()
	dst := zip.NewWriter(io.MultiWriter(f, digest))
	for _, entry := range src.File {
		if entry.Name == name {
			w, err := dst.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(w, "wrong\n"); err != nil {
				t.Fatal(err)
			}
		} else if err := dst.Copy(entry); err != nil {
			t.Fatal(err)
		}
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	r.SizeBytes = info.Size()
	r.SHA256 = fmt.Sprintf("%x", digest.Sum(nil))
	return r
}
