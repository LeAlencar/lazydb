package export

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/testutil"
)

func TestDeliverFilesCollision(t *testing.T) {
	b := demoBackend(t)
	for _, name := range []string{"report.zip", "receipt.json"} {
		t.Run(name, func(t *testing.T) {
			dir := testutil.RealTempDir(t)
			root, err := OpenDeliveryDirectory(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			path := filepath.Join(dir, name)
			bundleFixture(t, path, []byte("keep"))
			d := DeliveryOptions{Formats: []string{"csv"}}
			d.Report.Progress = func(int) { t.Fatal("read rows for an occupied destination") }
			r, err := DeliverFiles(t.Context(), b, "SELECT 1", d, root)
			if r.Verified || errcode.Classify(err, errcode.Failed) != errcode.ExportConflict || readReport(t, path) != "keep" {
				t.Fatal("unexpected conflict result", r, err)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
				t.Fatal("failed delivery left files", entries, err)
			}
		})
	}
}

func TestDeliverFilesReplacedReceipt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("cannot remove an open file on Windows")
	}
	dir := testutil.RealTempDir(t)
	root, err := OpenDeliveryDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	path := filepath.Join(dir, "receipt.json")
	d := DeliveryOptions{Formats: []string{"csv"}}
	d.Report.Progress = func(int) {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		bundleFixture(t, path, []byte("keep"))
	}
	r, err := DeliverFiles(t.Context(), demoBackend(t), "SELECT 1", d, root)
	if r.Verified || errcode.Classify(err, errcode.Failed) != errcode.ExportUnverified || readReport(t, path) != "keep" {
		t.Fatal("accepted or removed a replacement receipt", r, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal("failed receipt left a ZIP", entries, err)
	}
}

func TestDeliverChecksCopiedBytes(t *testing.T) {
	b := demoBackend(t)
	for _, fault := range []string{"same size", "new manifest and bytes", "bad manifest", "replace", "incomplete"} {
		t.Run(fault, func(t *testing.T) {
			t.Chdir(testutil.RealTempDir(t))
			root, err := openDelivery("delivery.zip")
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			stage := deliveryStage{root: root}
			result, err := Report(t.Context(), b, "SELECT 'aaaa' AS label", Options{stage: &stage, CSV: "rows.csv", Manifest: "manifest.json"})
			if err != nil {
				t.Fatal(err)
			}
			defer stage.pending.Discard()
			receipt := DeliveryReceipt{BundleInventory: BundleInventory{Version: 1, RowCount: result.RowCount, Metadata: *result.Metadata}}
			switch fault {
			case "same size", "new manifest and bytes":
				data := strings.Replace(readReport(t, "rows.csv"), "aaaa", "bbbb", 1)
				bundleFixture(t, "rows.csv", []byte(data))
				if fault == "new manifest and bytes" {
					var m Manifest
					if err := json.Unmarshal([]byte(readReport(t, "manifest.json")), &m); err != nil {
						t.Fatal(err)
					}
					m.Files[0].SHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
					raw, err := json.Marshal(m)
					if err != nil {
						t.Fatal(err)
					}
					bundleFixture(t, "manifest.json", append(raw, '\n'))
				}
			case "replace":
				data := readReport(t, "rows.csv")
				if err := os.Rename("rows.csv", "old.csv"); err != nil {
					t.Fatal(err)
				}
				bundleFixture(t, "rows.csv", []byte(data))
			case "bad manifest":
				bundleFixture(t, "manifest.json", []byte("{}"))
			case "incomplete":
				receipt.Metadata.Completeness = "unknown"
			}
			if err := stage.pack(t.Context(), io.Discard, &receipt, DeliveryOptions{}); err == nil {
				t.Fatal("accepted changed inputs")
			}
			if fault == "same size" && (len(receipt.Files) != 1 || receipt.Files[0].SHA256 == stage.declared.Files[0].SHA256) {
				t.Fatal("test did not exercise the SHA-256 check on the bytes copied into the ZIP")
			}
		})
	}
}

func TestDeliverRollback(t *testing.T) {
	b := demoBackend(t)
	for _, fault := range []string{"cancel export", "cancel ZIP", "change staged CSV", "change ZIP", "replace ZIP", "change directory", "receipt error"} {
		t.Run(fault, func(t *testing.T) {
			if runtime.GOOS == "windows" && (fault == "replace ZIP" || fault == "change directory") {
				t.Skip("cannot rename open files on Windows")
			}
			t.Chdir(testutil.RealTempDir(t))
			if err := os.Mkdir("dest", 0700); err != nil {
				t.Fatal(err)
			}
			d := DeliveryOptions{ZIP: "dest/report.zip", Formats: []string{"csv", "html"}}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if fault == "cancel ZIP" {
				ctx = bundleCancelContext{ctx, cancel, d.ZIP}
			}
			dir := "dest"
			d.Report.Progress = func(int) {
				switch fault {
				case "cancel export":
					cancel()
				case "change staged CSV":
					names, err := filepath.Glob("dest/*.csv")
					if err != nil || len(names) != 1 {
						t.Fatal(names, err)
					}
					raw := readReport(t, names[0])
					bundleFixture(t, names[0], []byte(strings.Replace(raw, "original", "modified", 1)))
				case "change ZIP":
					// The writer starts at offset zero. Trailing bytes beyond the
					// compressed stream must fail verification of the closed file.
					bundleFixture(t, d.ZIP, make([]byte, 64<<10))
				case "replace ZIP":
					if err := os.Remove(d.ZIP); err != nil {
						t.Fatal(err)
					}
					bundleFixture(t, d.ZIP, []byte("keep"))
				case "change directory":
					if os.Rename("dest", "old") != nil || os.Mkdir("dest", 0700) != nil {
						t.Fatal("cannot move destination")
					}
					dir = "old"
					bundleFixture(t, d.ZIP, []byte("keep"))
				}
			}
			calls := 0
			err := Deliver(ctx, b, "SELECT 'original' AS label", d, func(DeliveryReceipt) error {
				calls++
				return errors.New("private receipt failure")
			})
			if err == nil || strings.Contains(err.Error(), "private receipt failure") || (calls == 1) != (fault == "receipt error") {
				t.Fatal(err, calls)
			}
			if strings.HasPrefix(fault, "cancel") && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if (fault == "replace ZIP" || fault == "change directory") && readReport(t, d.ZIP) != "keep" {
				t.Fatal("changed a replacement")
			}
			want := 0
			if fault == "replace ZIP" {
				want = 1
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != want {
				t.Fatal("leftover files", entries, err)
			}
		})
	}
}

func TestDeliverRejectsLinkedDirectory(t *testing.T) {
	t.Chdir(testutil.RealTempDir(t))
	if err := os.Symlink(testutil.RealTempDir(t), "link"); err != nil {
		t.Skip(err)
	}
	err := Deliver(t.Context(), nil, "", DeliveryOptions{ZIP: "link/out.zip", Formats: []string{"csv"}}, func(DeliveryReceipt) error {
		t.Fatal("published receipt through a link")
		return nil
	})
	if err == nil {
		t.Fatal("accepted linked directory")
	}
	if files, err := os.ReadDir("link"); err != nil || len(files) > 0 {
		t.Fatal(err, files)
	}
}
