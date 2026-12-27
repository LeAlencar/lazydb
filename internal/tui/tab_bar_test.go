package tui

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

type unicodeTab struct{ db.Backend }

func (unicodeTab) Database() string { return "東京 Cafe\u0301 👩‍💻 São Paulo" }
func (unicodeTab) Driver() string   { return "sqlite" }
func (unicodeTab) Close()           {}

func TestTabBarWidthAndActivity(t *testing.T) {
	for _, icons := range []bool{true, false} {
		m := NewWithDSN(&config.Config{Appearance: config.Appearance{Icons: &icons, ReducedMotion: true}}, "fixture")
		for len(m.tabs) < 12 {
			m.addWorkspace("fixture")
		}
		for _, w := range m.tabs {
			w.pool = unicodeTab{}
		}
		active, busy, unread, idle := "›", "◌", "◆", "○"
		if !icons {
			active, busy, unread, idle = ">", "~", "#", "-"
		}
		m.production = true
		other := m.tabs[m.current-1]
		for _, width := range []int{32, 33, 41, 48, 60, 67, 68, 80, 100, 144, 320} {
			if step(&m, tea.WindowSizeMsg{Width: width, Height: 18}) != nil {
				t.Fatal("resizing an idle tab scheduled a timer")
			}
			var previous []tabHit
			for _, state := range []struct {
				activity tabActivity
				symbol   string
			}{
				{tabActivity{}, idle},
				{tabActivity{running: pageWork}, busy},
				{tabActivity{unread: true}, unread},
				{tabActivity{failed: exportWork}, "!"},
			} {
				other.tabActivity = state.activity
				bar, hits := m.workspaceBar()
				line := ansi.Strip(bar)
				if !utf8.ValidString(line) || ansi.StringWidth(line) != width || len(hits) < 3 ||
					!strings.Contains(line, "PROD") || !strings.Contains(line, active+"12P") {
					t.Fatalf("lost active or production cue at %d: %q", width, line)
				}
				if previous != nil && !slices.Equal(hits, previous) {
					t.Fatalf("activity moved mouse targets: %v -> %v", previous, hits)
				}
				previous = hits
				for _, hit := range hits {
					label := ansi.Cut(line, hit.start, hit.end)
					if hit.index == -1 {
						if label != " + " {
							t.Fatalf("clipped button at %d: %q", width, label)
						}
						continue
					}
					if !strings.Contains(label, strconv.Itoa(hit.index+1)) ||
						hit.index == m.current-1 && !strings.HasPrefix(label, state.symbol) {
						t.Fatalf("wrong cells at %d: %+v in %q", width, hit, line)
					}
				}
			}
		}
		m.Close()
	}
}

func TestTabBarClicks(t *testing.T) {
	t.Setenv("LAZYDB_MOUSE", "1")
	m := testApp(t)
	m.addWorkspace("other")
	defer func() { m.Close() }()
	m.tabs[0].pool = unicodeTab{}
	m.tabs[0].production = true
	click := func(x int) { step(&m, tea.MouseClickMsg{X: x, Y: 0, Button: tea.MouseLeft}) }
	for _, width := range []int{32, 68, 132} {
		step(&m, tea.WindowSizeMsg{Width: width, Height: 18})
		m.tabs[0].beginWork(sqlWork)
		bar, hits := m.workspaceBar()
		if !strings.Contains(ansi.Strip(bar), "◌ 1P") {
			t.Fatal("missing inactive production indicator", ansi.Strip(bar))
		}
		click(hits[0].start)
		if m.current != 0 || !m.production || m.running != sqlWork {
			t.Fatal("click on running indicator did not select its tab")
		}
		_, hits = m.workspaceBar()
		click(hits[1].end - 1)
		if m.current != 1 || m.production {
			t.Fatal("last cell of title selected the wrong tab")
		}
		_, hits = m.workspaceBar()
		click(hits[0].end)
		if m.picker == nil || m.current != 1 {
			t.Fatal("gap was included in the clickable label")
		}
		step(&m, tea.KeyPressMsg{Code: tea.KeyEscape})
	}
	_, hits := m.workspaceBar()
	click(hits[len(hits)-1].start + 1)
	if m.current != 2 || len(m.tabs) != 3 {
		t.Fatal("new-tab button missed")
	}
}
