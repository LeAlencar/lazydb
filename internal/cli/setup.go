package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/secretref"
	"github.com/spf13/pflag"
)

var errSetupUsage = errors.New("use lazydb setup in a terminal or lazydb setup --json for offline discovery")

type setupSource struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Example string `json:"example"`
}

var setupSources = []setupSource{
	{"demo", "Try the read-only demo", "lazydb --demo"},
	{"sqlite", "Existing SQLite file", "lazydb connections add local --sqlite ./data.db"},
	{"env", "Environment variable name", "lazydb connections add dev --env DATABASE_URL"},
	{"secret_ref", "External secret reference", "lazydb connections add live --secret-ref op://work/app/url --production"},
	{"keyring", "OS keyring instructions", "lazydb connections add work --keyring"},
}

type setupStatus struct {
	Sources   []setupSource              `json:"sources"`
	Providers []secretref.ProviderStatus `json:"providers"`
	SignIn    string                     `json:"sign_in"`
}

func setupGuide() any {
	return map[string]any{
		"wizard":  "Run lazydb setup with terminal input and output to review public settings and confirm before saving.",
		"offline": "lazydb setup --json lists sources and provider executables on PATH. No profile reads, sign-in checks or connections.",
		"sources": setupSources,
	}
}

func (o options) setup(ctx context.Context, f *pflag.FlagSet, duplicate string, in io.Reader, out, stderr io.Writer) int {
	terminal := isTerminal(in) && isTerminal(out)
	machine := o.json || o.format == "json" || !terminal && o.format == ""
	invalid := duplicate != "" || f.NArg() != 1
	f.Visit(func(flag *pflag.Flag) {
		if flag.Name != "json" && flag.Name != "format" {
			invalid = true
		}
	})
	if f.Changed("format") && o.format != "json" && (o.format != "table" || o.json) {
		invalid = true
	}
	if invalid || f.Changed("json") && !o.json {
		return report(stderr, machine, 2, errSetupUsage)
	}
	status := setupStatus{Sources: setupSources, Providers: secretref.CheckProviders(), SignIn: "not_checked"}
	if machine {
		return output(out, stderr, status)
	}
	if o.format == "table" {
		var table strings.Builder
		for _, source := range status.Sources {
			fmt.Fprintf(&table, "%-28s %s\n", source.Label, source.Example)
		}
		_, err := fmt.Fprintln(out, table.String()+"\n"+status.providerSummary())
		if err != nil {
			return report(stderr, false, 1, err)
		}
		return 0
	}
	m := newSetupWizard(status)
	_, err := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(in), tea.WithOutput(out)).Run()
	if err != nil && !errors.Is(err, tea.ErrInterrupted) && ctx.Err() == nil {
		return report(stderr, false, 1, errors.New("cannot run setup, check your terminal"))
	}
	if err != nil || ctx.Err() != nil {
		m.confirmed = false
	}
	if err := m.finish(ctx, out); err != nil {
		return report(stderr, false, 1, err)
	}
	return 0
}

func (s setupStatus) providerSummary() string {
	var rows []string
	for _, p := range s.Providers {
		state := "missing"
		if p.Available {
			state = "found"
		}
		rows = append(rows, fmt.Sprintf("%-5s  %-7s  %s", p.Executable, state, p.Format))
	}
	return "Provider CLIs on PATH · Sign-in not checked\n" + strings.Join(rows, "\n")
}

func (m *setupWizard) finish(ctx context.Context, out io.Writer) error {
	if !m.confirmed {
		fmt.Fprintln(out, "Setup cancelled. Nothing saved.")
		return nil
	}
	source := m.status.Sources[m.selected]
	switch source.ID {
	case "demo":
		fmt.Fprintln(out, "The demo runs in memory. No profile needed.")
		fmt.Fprintln(out, "  lazydb --demo ping --json\n  lazydb --demo")
		return nil
	case "keyring":
		fmt.Fprintln(out, "Nothing saved. Run this in a private terminal with a new profile name.")
		fmt.Fprintln(out, "Add --production for browser confirmation. Enter the URL only at the hidden prompt.")
		fmt.Fprintln(out, "  "+source.Example+"\n  lazydb --conn work ping --json\n  lazydb --conn work")
		return nil
	}

	// Re-read after review to pick up intervening edits. As with import,
	// the atomic save itself does not lock out concurrent config writers.
	next, err := m.plan()
	if err != nil {
		return err
	}
	c := next.Connections[len(next.Connections)-1]
	if m.step != reviewProfile || c != m.preview {
		return errors.New("the profile changed after review, run setup again")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := config.Save(next); err != nil {
		return errcode.Redact(err, "cannot save the profile, check config.json permissions")
	}

	fmt.Fprintf(out, "Saved %q. No connection attempted.\n", c.Name)
	switch source.ID {
	case "env":
		fmt.Fprintf(out, "Set %s privately to the database URL in this shell.\n", c.Env)
	case "secret_ref":
		program, _, _ := strings.Cut(string(c.SecretRef), "://")
		fmt.Fprintf(out, "Make sure %s is on PATH and signed in privately.\n", program)
	}
	fmt.Fprintf(out, "Test the connection, then open the browser.\n  lazydb --conn %q ping --json\n  lazydb --conn %q\n", c.Name, c.Name)
	return nil
}
