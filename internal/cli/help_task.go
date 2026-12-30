package cli

import (
	"errors"
	"io"
	"slices"

	"github.com/spf13/pflag"
)

const (
	taskHelpSyntax   = "lazydb help task [KEY [--limit N]] --json"
	defaultTaskLimit = 6
	maxTaskLimit     = 10
)

var errTaskHelpUsage = errors.New("expected " + taskHelpSyntax + ", list exact keys with lazydb help task --json")

type helpTask struct {
	Key         string `json:"key"`
	Description string `json:"description"`
	forms       []taskForm
}

// Rank forms by relevance to each task. Resolve (name, id) against the same
// registry as brief and scoped help. Effects describe the operation, not help.
type taskForm struct {
	name, id, reads, writes string
}

var helpTasks = []helpTask{
	{"discovery", "Find a connection and inspect catalog metadata", []taskForm{
		{"connections", "", "local", "none"},
		{"ping", "", "catalog", "none"},
		{"schemas", "", "catalog", "none"},
		{"tables", "", "catalog", "none"},
		{"describe", "", "catalog", "none"},
		{"context", "", "catalog", "optional_files"},
		{"search", "", "catalog", "none"},
		{"join", "", "catalog", "none"},
		{"databases", "", "catalog", "none"},
		{"capabilities", "", "local", "none"},
	}},
	{"preview", "Sample a saved report or read-only query", []taskForm{
		{"report preview", "", "query", "none"},
		{"query", "", "query", "none"},
		{"report describe", "", "local", "none"},
	}},
	{"delivery", "Export a saved report to a verified ZIP or new files", []taskForm{
		{"report deliver", "", "query", "files"},
		{"report run", "", "query", "optional_files"},
		{"report describe", "", "local", "none"},
		{"report list", "", "local", "none"},
		{"report presets", "", "local", "none"},
	}},
	{"verify", "Verify existing files or package reviewed exports offline", []taskForm{
		{"report verify", "", "local", "none"},
		{"report bundle", "", "local", "files"},
	}},
	{"render", "Display, export or summarize supplied rows offline", []taskForm{
		{"render", "", "local", "optional_files"},
		{"workbook", "", "local", "files"},
		{"stats", "", "local", "none"},
	}},
	{"review", "Review proposed SQL or an MCP approval request", []taskForm{
		{"sql", "", "local", "none"},
		{"draft", "", "catalog", "interactive"},
		{"explain", "", "plan", "none"},
		{"approvals", "", "inbox", "decision"},
	}},
	{"compare", "Compare local rows, schemas, queries or saved report periods", []taskForm{
		{"diff", "rows", "local", "none"},
		{"diff", "schema", "catalog", "none"},
		{"diff query", "", "query", "none"},
		{"report compare", "", "query", "none"},
	}},
}

func taskGuide(version string) any {
	return map[string]any{
		"schema_version": 1, "version": version, "usage": taskHelpSyntax,
		"default_limit": defaultTaskLimit, "max_limit": maxTaskLimit, "tasks": helpTasks,
	}
}

type taskCommand struct {
	indexCommand
	Reads      string `json:"reads"`
	Writes     string `json:"writes"`
	ScopedHelp string `json:"scoped_help"`
}

type taskResult struct {
	SchemaVersion int           `json:"schema_version"`
	Version       string        `json:"version"`
	Task          string        `json:"task"`
	Commands      []taskCommand `json:"commands"`
	Truncated     bool          `json:"truncated"`
	Omitted       int           `json:"omitted"`
}

func (o options) taskHelp(f *pflag.FlagSet, version string, invalid bool, out, stderr io.Writer) int {
	// Require exactly one JSON selector and allow --limit only with a key.
	flags, limit := 1, defaultTaskLimit
	if f.Changed("limit") {
		flags++
		limit = o.limit
		invalid = invalid || f.NArg() != 3 || limit < 1 || limit > maxTaskLimit
	}
	if invalid || f.NArg() > 3 || f.NFlag() != flags || !o.json && o.format != "json" {
		return report(stderr, true, 2, errTaskHelpUsage)
	}
	if f.NArg() == 2 {
		return output(out, stderr, taskGuide(version))
	}
	i := slices.IndexFunc(helpTasks, func(t helpTask) bool { return t.Key == f.Arg(2) })
	if i < 0 {
		return report(stderr, true, 2, errTaskHelpUsage)
	}
	task := helpTasks[i]
	n := min(limit, len(task.forms))
	result := taskResult{
		SchemaVersion: 1, Version: version, Task: task.Key,
		Truncated: n < len(task.forms), Omitted: len(task.forms) - n,
	}
	for _, ref := range task.forms[:n] {
		j := slices.IndexFunc(commands, func(cmd command) bool {
			return cmd.Name == ref.name && cmd.formID() == ref.id
		})
		if j < 0 {
			return report(stderr, true, 1, errors.New("unregistered task help form"))
		}
		cmd := commands[j]
		result.Commands = append(result.Commands, taskCommand{
			indexCommand: cmd.indexEntry(), Reads: ref.reads, Writes: ref.writes,
			ScopedHelp: "lazydb help " + cmd.Name + " --json",
		})
	}
	return output(out, stderr, result)
}
