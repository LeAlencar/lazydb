package export

import (
	"context"
	"errors"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/testutil"
)

func TestDeliveryReviewRollback(t *testing.T) {
	b := demoBackend(t)
	for _, fault := range []string{"cancel", "decline", "changed", "stale", "replace", "missing", "existing", "conflict", "receipt", "mask", "position", "partial", "prompt"} {
		t.Run(fault, func(t *testing.T) {
			if runtime.GOOS == "windows" && (fault == "replace" || fault == "missing") {
				t.Skip("cannot rename or unlink an open file on Windows")
			}
			t.Chdir(testutil.RealTempDir(t))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			mask, _ := ParseMask([]string{"email"})
			d := DeliveryOptions{ZIP: "new.zip", Formats: []string{"csv", "html"}, Report: Options{Mask: mask}}
			beforeReview := false
			want := errcode.ExportUnverified
			switch fault {
			case "mask":
				d.Report.Mask = Mask{}
				beforeReview = true
			case "position":
				d.RequiredMasks = []int{0}
				beforeReview = true
			case "partial":
				d.Report.Limit = 1
				beforeReview, want = true, errcode.ExportIncomplete
			case "existing":
				bundleFixture(t, d.ZIP, []byte("keep"))
				beforeReview, want = true, errcode.ExportConflict
			case "conflict":
				want = errcode.ExportConflict
			case "cancel", "decline":
				want = errcode.Cancelled
			case "receipt", "prompt":
				want = errcode.Failed
			}
			var reviewed, emitted bool
			var replacement string
			d.Review = func(r DeliveryReview) error {
				reviewed = true
				files, err := os.ReadDir(".")
				if err != nil || len(files) != 1 || !strings.HasPrefix(files[0].Name(), ".lazydb-review-") {
					t.Fatal("expected only a private staged archive", files, err)
				}
				path := files[0].Name()
				data := []byte(readReport(t, path))
				if r.RowCount != 2 || r.ColumnCount != 2 || !slices.Equal(r.MaskedColumns, []int{1}) || len(r.Files) != 2 || int64(len(data)) != r.SizeBytes {
					t.Fatal("unexpected review metadata")
				}
				for _, f := range r.Files {
					if len(f.Excerpt) != 1024 || !f.Partial || !strings.Contains(f.Excerpt, "[REDACTED]") || strings.Contains(f.Excerpt, "private") {
						t.Fatal("unbounded or unmasked excerpt")
					}
				}
				switch fault {
				case "cancel":
					cancel()
				case "decline":
					return context.Canceled
				case "prompt":
					return errors.New("private prompt failure")
				case "changed":
					info, err := os.Stat(path)
					if err != nil {
						t.Fatal(err)
					}
					data[len(data)/2] ^= 1
					bundleFixture(t, path, data)
					if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
						t.Fatal(err)
					}
				case "stale":
					then := time.Unix(1, 0)
					if err := os.Chtimes(path, then, then); err != nil {
						t.Fatal(err)
					}
				case "replace", "missing":
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
					if fault == "replace" {
						bundleFixture(t, path, []byte("keep"))
						replacement = path
					}
				case "conflict":
					bundleFixture(t, d.ZIP, []byte("keep"))
				}
				return nil
			}
			err := Deliver(ctx, b, "SELECT 'abc' AS code, 'private' AS email UNION ALL SELECT printf('%02048d',0), 'private'", d, func(DeliveryReceipt) error {
				emitted = true
				return errors.New("private receipt failure")
			})
			if err == nil || errcode.Classify(err, errcode.Failed) != want || strings.Contains(err.Error(), "private prompt") || reviewed == beforeReview || emitted != (fault == "receipt") {
				t.Fatal(err, reviewed, emitted)
			}
			if fault == "existing" || fault == "conflict" {
				replacement = d.ZIP
			}
			if replacement != "" && readReport(t, replacement) != "keep" {
				t.Fatal("removed or changed a replacement")
			}
			entries, err := os.ReadDir(".")
			if err != nil || len(entries) > 1 || (len(entries) == 1) != (replacement != "") {
				t.Fatal("staging leaked", entries, err)
			}
		})
	}
}
