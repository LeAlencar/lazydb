package cli

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestPDFDiscovery(t *testing.T) {
	out, _ := run(t, "", 0, "--help", "--json")
	var guide struct {
		Flags          map[string]any
		Report, Render struct{ Outputs []string }
	}
	if err := json.Unmarshal([]byte(out), &guide); err != nil || guide.Flags["pdf"] == nil ||
		!slices.Contains(guide.Report.Outputs, "--pdf") || !slices.Contains(guide.Render.Outputs, "--pdf") {
		t.Fatal("missing --pdf in guide", err)
	}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		script, err := completion(shell)
		want := "$pending == --pdf"
		if shell == "fish" {
			want = "-l pdf -r -F"
		}
		if err != nil || !strings.Contains(script, want) {
			t.Fatalf("missing %s path completion for PDF: %v", shell, err)
		}
	}
}
