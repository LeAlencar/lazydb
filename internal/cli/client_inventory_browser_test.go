package cli

import (
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui"
)

// Drive the public model on the same saved inventory used by the CLI. With
// reduced motion the commands settle without a terminal or a ticking spinner.
type inventoryBrowser struct {
	t     *testing.T
	model tui.Model
}

func openInventoryBrowser(t *testing.T, selector string) *inventoryBrowser {
	t.Helper()
	cfg, err := config.Load()
	if err != nil {
		t.Fatal("cannot reopen inventory")
	}
	cfg.ActiveConnIndex, err = cfg.ResolveConnection(selector)
	if err != nil {
		t.Fatal("cannot select inventory workspace")
	}
	b := &inventoryBrowser{t: t, model: tui.NewWithDSN(cfg, "")}
	t.Cleanup(func() { b.model.Close() })
	b.frame(100, 28)
	b.drive(b.model.Init(), 0)
	return b
}

func (b *inventoryBrowser) drive(cmd tea.Cmd, depth int) {
	if cmd == nil {
		return
	}
	if depth > 32 {
		b.t.Fatal("workspace commands did not settle")
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, next := range batch {
			b.drive(next, depth+1)
		}
		return
	}
	updated, next := b.model.Update(msg)
	b.model = updated.(tui.Model)
	b.drive(next, depth+1)
}

func (b *inventoryBrowser) send(messages ...tea.Msg) {
	for _, msg := range messages {
		updated, cmd := b.model.Update(msg)
		b.model = updated.(tui.Model)
		b.drive(cmd, 0)
	}
}

func (b *inventoryBrowser) frame(w, h int) string {
	b.t.Helper()
	b.send(tea.WindowSizeMsg{Width: w, Height: h})
	frame := ansi.Strip(b.model.View().Content)
	lines := strings.Split(frame, "\n")
	if len(lines) != h || !utf8.ValidString(frame) {
		b.t.Fatal("invalid terminal frame")
	}
	for _, line := range lines {
		if ansi.StringWidth(line) > w {
			b.t.Fatalf("inventory frame exceeds %d cells", w)
		}
	}
	return frame
}

func (b *inventoryBrowser) choose(c inventoryClient, entry string) {
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	b.send(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl}, tea.KeyPressMsg{Code: 's', Text: "s"},
		tea.PasteMsg{Content: c.name}, enter, tea.PasteMsg{Content: entry}, enter)
}

func (b *inventoryBrowser) checkResult(c, other inventoryClient) {
	b.t.Helper()
	for _, size := range [][2]int{{32, 12}, {100, 28}} {
		frame := b.frame(size[0], size[1])
		if !strings.Contains(frame, c.row[0]) || strings.Contains(frame, other.row[0]) || strings.Contains(frame, other.snippet) {
			b.t.Fatalf("wrong active query result at width %d", size[0])
		}
		if size[0] == 100 && !strings.Contains(frame, c.snippet) {
			b.t.Fatal("active editor lost its client draft")
		}
	}
}

func checkInventoryWorkspaces(t *testing.T, first, middle, guarded inventoryClient) {
	t.Cleanup(func() { theme.Configure(config.Appearance{}) })
	b := openInventoryBrowser(t, first.alias())
	run := tea.KeyPressMsg{Code: tea.KeyF5}
	esc := tea.KeyPressMsg{Code: tea.KeyEscape}
	b.choose(first, "Local order")
	b.send(run)
	b.checkResult(first, middle)
	// The identical label in a different workspace must not replace a draft.
	b.choose(middle, "Local order")
	if !strings.Contains(b.frame(100, 28), "Select a client tab or profile first") {
		t.Fatal("inactive client snippet was not blocked")
	}
	b.send(esc)
	b.checkResult(first, middle)
	b.choose(middle, "Detail")
	if frame := b.frame(100, 28); !strings.Contains(frame, middle.name+" / "+middle.detail) || !strings.Contains(frame, middle.source+" · text") || strings.Contains(frame, first.detail) {
		t.Fatal("repeated report label selected the wrong definition")
	}
	b.send(esc)
	b.checkResult(first, middle)
	b.choose(middle, middle.alias())
	b.choose(middle, "Local order")
	b.send(run)
	b.checkResult(middle, first)
	b.send(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl}, tea.KeyPressMsg{Code: '1', Text: "1"})
	b.checkResult(first, middle)

	b.choose(guarded, guarded.alias())
	b.choose(guarded, "Local order")
	b.send(run)
	if !strings.Contains(b.frame(32, 12), "PROD") || !strings.Contains(b.frame(100, 28), "Run SQL on production?") {
		t.Fatal("guarded workspace lost production review")
	}
	b.send(esc)
	// Reopen by canonical name with empty editors. Only persisted SQL can
	// appear, and cancelling the production review must have stored nothing.
	for _, c := range []inventoryClient{first, middle, guarded} {
		fresh := openInventoryBrowser(t, c.profile)
		fresh.send(tea.KeyPressMsg{Code: tea.KeyF3})
		frame := fresh.frame(100, 28)
		if !strings.Contains(frame, "SQL history") || strings.Contains(frame, "No matches") != c.guarded {
			t.Fatal("unexpected SQL history after reopening workspace")
		}
		for _, candidate := range []inventoryClient{first, middle, guarded} {
			if strings.Contains(frame, candidate.snippet) != (candidate.profile == c.profile && !c.guarded) {
				t.Fatal("SQL history crossed workspace boundaries")
			}
		}
	}
	t.Log("workspace checks passed at 32x12 and 100x28 with reduced motion, Unicode results, production review and persisted history")
	b.checkRename(first, middle)
}

// Change only the client name. Even on the same saved profile and database,
// a new client identity must not inherit the pinned tab's SQL history.
func (b *inventoryBrowser) checkRename(first, middle inventoryClient) {
	t := b.t
	prefix := tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl}
	b.send(prefix, tea.KeyPressMsg{Code: '1', Text: "1"}, prefix, tea.KeyPressMsg{Code: 's', Text: "s"}, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	renamed := first
	renamed.name = "renamed"
	for _, choice := range []string{"rename", first.name, renamed.name} {
		b.send(tea.PasteMsg{Content: choice}, tea.KeyPressMsg{Code: tea.KeyEnter})
	}
	if frame := b.frame(100, 28); !strings.Contains(frame, "Review change") || !strings.Contains(frame, first.profile) || inventoryData([]byte(frame)) {
		t.Fatal("invalid or unsafe workspace review")
	}
	b.send(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
	if frame := b.frame(100, 28); !strings.Contains(frame, "Pinned") || !strings.Contains(frame, "Saved") {
		t.Fatal("renaming lost the original tab identity")
	}
	esc := tea.KeyPressMsg{Code: tea.KeyEscape}
	b.send(esc, esc)
	b.checkResult(first, middle)
	inventoryCLI(t, 2, nil, "--conn", first.alias(), "report", "preview", "orders")
	renamed.checkAlias(t)
	fresh := openInventoryBrowser(t, renamed.alias())
	fresh.send(tea.KeyPressMsg{Code: tea.KeyF3})
	if frame := fresh.frame(100, 28); !strings.Contains(frame, "SQL history") || !strings.Contains(frame, "No matches") || strings.Contains(frame, first.snippet) {
		t.Fatal("renamed client inherited SQL history")
	}
	t.Log("rename kept the original tab pinned and isolated history under the new alias")
}
