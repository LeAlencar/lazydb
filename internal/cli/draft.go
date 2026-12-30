package cli

import (
	"context"
	"errors"
	"io"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui"
	"github.com/spf13/pflag"
)

var errDraftUsage = errors.New("use lazydb draft (--demo | --conn NAME) [-f PATH] with SQL from a file or piped stdin")

func (o options) draft(ctx context.Context, f *pflag.FlagSet, duplicate string, in io.Reader, out, stderr io.Writer) int {
	terminal := isTerminal(out)
	target := f.Changed("demo") != f.Changed("conn") && (o.demo || strings.TrimSpace(o.name) != "")
	invalid := duplicate != "" || f.NArg() != 1 || !target || f.Changed("file") && o.file == ""
	f.Visit(func(flag *pflag.Flag) {
		if flag.Name != "demo" && flag.Name != "conn" && flag.Name != "file" {
			invalid = true
		}
	})
	if invalid {
		return report(stderr, !terminal || o.json || o.format == "json", 2, errDraftUsage)
	}
	if !terminal {
		return report(stderr, true, 2, errors.New("draft requires terminal output"))
	}
	if o.file == "-" {
		o.file = ""
	}
	keyboardInput := isTerminal(in)
	if o.file == "" && (in == nil || keyboardInput) {
		return report(stderr, false, 2, errDraftUsage)
	}

	// Keep the SQL stream completely separate from the key decoder. Check
	// for a controlling terminal before touching any profile or credential.
	keys := in
	if !keyboardInput {
		keyboard, screen, err := tea.OpenTTY()
		if err != nil {
			return report(stderr, false, 2, errors.New("draft requires a controlling terminal for keyboard input"))
		}
		defer keyboard.Close()
		if screen != keyboard {
			defer screen.Close()
		}
		keys = keyboard
	}
	cfg, err := config.Load()
	if err != nil {
		return report(stderr, false, 1, profileError(err))
	}
	if err := cfg.ValidatePreferences(); err != nil {
		return report(stderr, false, 2, err)
	}
	dsn := db.DemoDSN
	if !o.demo {
		index, err := cfg.ResolveConnection(o.name)
		if err != nil || cfg.Connections[index].Validate() != nil {
			return report(stderr, false, 2, errors.New("choose one valid saved connection, see lazydb connections"))
		}
		cfg.ActiveConnIndex = index
		dsn = "" // Let the browser open the selected profile with its normal guards.
	}
	m, err := tui.NewWithDraft(cfg, dsn, o.file, in)
	if err != nil {
		return report(stderr, false, 2, err)
	}
	final, err := tea.NewProgram(m, tea.WithContext(ctx), tea.WithFilter(tui.FilterEditorInterrupt), tea.WithInput(keys), tea.WithOutput(out)).Run()
	if model, ok := final.(tui.Model); ok {
		model.Close()
		if err == nil && model.SavePalette() != nil {
			return report(stderr, false, 1, errors.New("cannot save private palette preferences"))
		}
	} else {
		m.Close()
	}
	if err != nil && ctx.Err() == nil && !errors.Is(err, tea.ErrInterrupted) {
		return report(stderr, false, 1, errors.New("cannot run the draft editor, check your terminal"))
	}
	return 0
}
