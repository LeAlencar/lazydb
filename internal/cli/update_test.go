package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/update"
)

func fakeUpdate(t *testing.T) *[]bool {
	t.Helper()
	old := runUpdate
	t.Cleanup(func() { runUpdate = old })
	var calls []bool
	runUpdate = func(ctx context.Context, version string, apply bool) (update.Result, error) {
		if version != "test" {
			t.Fatalf("unexpected current version %q", version)
		}
		calls = append(calls, apply)
		r := update.Result{Current: "v1.0.0", Latest: "v1.1.0", Status: "available", Asset: "lazydb_v1.1.0_linux_amd64.tar.gz", NextStep: "Run lazydb update --apply"}
		if apply {
			r.Status, r.NextStep = "updated", ""
		}
		return r, ctx.Err()
	}
	return &calls
}

func TestUpdateCLI(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", "private")
	calls := fakeUpdate(t)
	form := readCommandHelp(t, "update").Forms[0]
	if form.Flags["apply"] == nil || form.Flags["apply"].Required || len(form.Flags) != 3 {
		t.Fatal("unexpected update flags")
	}
	for _, args := range [][]string{{"--version"}, {"--help", "--json"}, {"--demo", "ping"}, {"update", "--help", "--apply"}} {
		run(t, "", 0, args...)
	}
	for _, args := range [][]string{
		{"update", "private"}, {"update", "--yes"}, {"update", "--dry-run"}, {"update", "--demo=false"},
		{"update", "--apply", "--conn", "private"}, {"update", "--apply", "--apply"},
		{"setup", "--apply", "--json"}, {"update", "--apply", "--grant", "private"},
		{"update", "--apply", "--op-item", "op://private/item"},
		{"update", "--apply=false"}, {"update", "--apply=private"}, {"update", "--json", "--format=csv"},
		{"update", "--format=table", "--json"}, {"update", "--format=json", "--format=json"},
		{"update", "--unknown=private"}, {"--apply", "drivers"},
	} {
		_, msg := run(t, "", 2, args...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
	if len(*calls) != 0 {
		t.Fatal("help, other commands or invalid input requested an update")
	}
	for _, apply := range []bool{false, true} {
		args := []string{"update"}
		want := "available"
		if apply {
			args = append(args, "--apply")
			want = "updated"
		}
		out, _ := run(t, "", 0, append(args, "--json")...)
		checkHelpSchema(t, form.Result, out, true)
		if !strings.Contains(out, `"status":"`+want+`"`) {
			t.Fatal(out)
		}
		out, _ = run(t, "", 0, append(args, "--format", "table")...)
		if !strings.Contains(out, "v1.0.0") || !strings.Contains(out, "v1.1.0") || strings.Contains(out, "--apply") == apply {
			t.Fatal(out)
		}
	}
	if len(*calls) != 4 || (*calls)[0] || (*calls)[1] || !(*calls)[2] || !(*calls)[3] {
		t.Fatal("unexpected installation opt-in", *calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out, stderr bytes.Buffer
	if Run(ctx, "test", []string{"update", "--json"}, nil, &out, &stderr) != 1 || out.Len() != 0 || !strings.Contains(stderr.String(), `"code":"cancelled"`) {
		t.Fatal("missing cancellation failure", stderr.String())
	}
}
