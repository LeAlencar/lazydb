package schedule

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTemplateVersionReferences(t *testing.T) {
	f := setup(t)
	f.enable(t)
	if _, err := Change("send", "pause", f.now); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(f.reports, "orders.sql"), "SELECT id FROM orders")
	writeFile(t, f.job, strings.Replace(f.body, "preset='review'", "report='orders'\nformats=['csv']", 1))
	if _, err := Review("direct", f.job, f.now, true); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(f.reports, "orders.sql")); err != nil {
		t.Fatal(err)
	}
	got, err := TemplateReferences(t.Context(), "orders", []string{"review"})
	if err != nil || !slices.Equal(got, []string{"direct", "send"}) {
		t.Fatal("lost references to moved SQL", got, err)
	}
	if unrelated, err := TemplateReferences(t.Context(), "other", nil); err != nil || len(unrelated) != 0 {
		t.Fatal("included unrelated jobs", err)
	}
}
