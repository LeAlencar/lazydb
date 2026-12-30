package cli

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestTaskHelpRegistry(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", "")
	t.Setenv("LAZYDB_AUDIT_DIR", "")
	list, _ := run(t, "", 0, "help", "task", "--json")
	var index struct {
		SchemaVersion int        `json:"schema_version"`
		Version       string     `json:"version"`
		Usage         string     `json:"usage"`
		DefaultLimit  int        `json:"default_limit"`
		MaxLimit      int        `json:"max_limit"`
		Tasks         []helpTask `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(list), &index); err != nil || index.SchemaVersion != 1 || index.Version != "test" ||
		index.Usage != "lazydb help task [KEY [--limit N]] --json" || index.DefaultLimit != 6 || index.MaxLimit != 10 {
		t.Fatalf("invalid task index: %v, %s", err, list)
	}
	full, _ := run(t, "", 0, "--help", "--json")
	var guide struct {
		Tasks json.RawMessage `json:"task_help"`
	}
	if err := json.Unmarshal([]byte(full), &guide); err != nil || string(guide.Tasks) != strings.TrimSpace(list) {
		t.Fatal("task discovery differs from global JSON help")
	}
	if text, _ := run(t, "", 0, "--help"); !strings.Contains(text, index.Usage) {
		t.Fatal("missing task help in terminal guide")
	}

	var keys []string
	for _, task := range index.Tasks {
		keys = append(keys, task.Key)
		if task.Description == "" {
			t.Fatalf("missing description for %s", task.Key)
		}
		out, _ := run(t, "", 0, "help", "task", task.Key, "--limit", strconv.Itoa(index.MaxLimit), "--json")
		var all taskResult
		if err := json.Unmarshal([]byte(out), &all); err != nil || all.SchemaVersion != 1 || all.Version != "test" ||
			all.Task != task.Key || all.Truncated || all.Omitted != 0 || len(all.Commands) == 0 || len(all.Commands) > index.MaxLimit {
			t.Fatalf("invalid matches: %v, %s", err, out)
		}
		seen := map[[2]string]bool{}
		for _, entry := range all.Commands {
			key := [2]string{entry.Name, entry.ID}
			if seen[key] || entry.ScopedHelp != "lazydb help "+entry.Name+" --json" {
				t.Fatalf("duplicate or misdirected entry: %+v", entry)
			}
			seen[key] = true
			doc := readCommandHelp(t, entry.Name)
			if !slices.ContainsFunc(doc.Forms, func(form helpForm) bool {
				return form.ID == entry.ID && form.Description == entry.Description
			}) {
				t.Fatalf("missing scoped form for %+v", entry)
			}
		}
		out, _ = run(t, "", 0, "help", "task", task.Key, "--json")
		var defaults taskResult
		n := min(index.DefaultLimit, len(all.Commands))
		if err := json.Unmarshal([]byte(out), &defaults); err != nil || !reflect.DeepEqual(defaults.Commands, all.Commands[:n]) ||
			defaults.Omitted != len(all.Commands)-n || defaults.Truncated != (defaults.Omitted > 0) {
			t.Fatalf("incorrect default selection: %v, %s", err, out)
		}
	}
	if !slices.Equal(keys, []string{"discovery", "preview", "delivery", "verify", "render", "review", "compare"}) {
		t.Fatalf("unexpected task keys: %v", keys)
	}
}

func TestTaskHelpEffects(t *testing.T) {
	isolatedCLI(t)
	for _, tc := range []struct{ key, name, id, reads, writes string }{
		{"discovery", "connections", "", "local", "none"},
		{"discovery", "describe", "", "catalog", "none"},
		{"discovery", "context", "", "catalog", "optional_files"},
		{"preview", "report preview", "", "query", "none"},
		{"preview", "query", "", "query", "none"},
		{"delivery", "report deliver", "", "query", "files"},
		{"delivery", "report run", "", "query", "optional_files"},
		{"verify", "report verify", "", "local", "none"},
		{"verify", "report bundle", "", "local", "files"},
		{"render", "render", "", "local", "optional_files"},
		{"review", "sql", "", "local", "none"},
		{"review", "draft", "", "catalog", "interactive"},
		{"review", "explain", "", "plan", "none"},
		{"review", "approvals", "", "inbox", "decision"},
		{"compare", "diff", "rows", "local", "none"},
		{"compare", "diff", "schema", "catalog", "none"},
	} {
		out, _ := run(t, "", 0, "help", "task", tc.key, "--json")
		var result taskResult
		if err := json.Unmarshal([]byte(out), &result); err != nil || !slices.ContainsFunc(result.Commands, func(c taskCommand) bool {
			return c.Name == tc.name && c.ID == tc.id && c.Reads == tc.reads && c.Writes == tc.writes
		}) {
			t.Fatalf("missing %+v in %s", tc, out)
		}
	}
}

func TestTaskHelpBytes(t *testing.T) {
	isolatedCLI(t)
	size := func(args ...string) int {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := Run(t.Context(), "dev", args, nil, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
			t.Fatalf("%v: status %d, %s", args, code, stderr.String())
		}
		return stdout.Len()
	}
	brief := size("help", "--brief", "--json")
	t.Logf("brief (%d forms): %d bytes", len(commands), brief)
	for _, task := range helpTasks {
		n := size("help", "task", task.Key, "--json")
		t.Logf("%s: %d bytes", task.Key, n)
		if n >= brief || n > 2048 {
			t.Errorf("%s: expected at most 2 KiB and smaller than brief", task.Key)
		}
	}
}
