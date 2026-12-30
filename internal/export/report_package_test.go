package export

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/chart"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/testutil"
)

func TestReportPackageVerifiedPublication(t *testing.T) {
	for _, fault := range []string{"same size", "truncated", "occupied", "cancel"} {
		t.Run(fault, func(t *testing.T) {
			t.Chdir(testutil.RealTempDir(t))
			root, err := openDelivery("out.zip")
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			out, err := createPrivate(root, "stage")
			if err != nil {
				t.Fatal(err)
			}
			defer out.discard()
			data := []byte("verified package bytes")
			if _, err := out.Write(data); err != nil {
				t.Fatal(err)
			}
			if err := out.Close(); err != nil {
				t.Fatal(err)
			}
			r := PackageReceipt{SizeBytes: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			want := errcode.ExportUnverified
			switch fault {
			case "same size":
				data[0] ^= 1
				bundleFixture(t, out.path, data)
			case "truncated":
				bundleFixture(t, out.path, data[:3])
			case "occupied":
				bundleFixture(t, "out.zip", []byte("keep"))
				want = errcode.ExportConflict
			case "cancel":
				cancel()
				want = errcode.Cancelled
			}
			err = r.publish(ctx, out, "out.zip")
			if err == nil || errcode.Classify(err, errcode.Failed) != want {
				t.Fatal("published an invalid package", err)
			}
			if fault == "occupied" {
				if readReport(t, "out.zip") != "keep" {
					t.Fatal("changed existing destination")
				}
			} else if _, err := os.Lstat("out.zip"); !os.IsNotExist(err) {
				t.Fatal("unexpected package", err)
			}
		})
	}
}

func TestReportPackagePresentationFailures(t *testing.T) {
	b := demoBackend(t)
	t.Chdir(testutil.RealTempDir(t))
	s := PackageSection{ID: "first", Name: "First", SQL: "SELECT 'a' AS item, 1 AS total", Limit: 1}
	mask, _ := ParseMask([]string{"total"})
	for _, later := range []PackageSection{
		{SQL: "SELECT 1 WHERE 0", Limit: 1, Metric: true},
		{SQL: s.SQL, Limit: 1, Metric: true},
		{SQL: s.SQL, Limit: 1, Mask: mask, Chart: &chart.Spec{Kind: "line", X: "item", Y: "total"}},
	} {
		later.ID, later.Name = "last", "Last"
		err := ReportPackage(t.Context(), b, PackageOptions{ZIP: "out.zip", Sections: []PackageSection{s, later}}, func(PackageReceipt) error { t.Fatal("unexpected receipt"); return nil })
		if err == nil || !strings.Contains(err.Error(), "section 2") {
			t.Fatal(err)
		}
		if entries, err := os.ReadDir("."); err != nil || len(entries) != 0 {
			t.Fatal("unexpected package", entries, err)
		}
	}
	var dst bytes.Buffer
	remaining := int64(1)
	_, err := (PackageOptions{Sections: []PackageSection{s}}).writePackage(t.Context(), b, budgetWriter{&dst, &remaining})
	if err == nil || errors.Is(err, context.Canceled) {
		t.Fatal("failed ZIP write succeeded", err)
	}
}
