package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

func editApp(t *testing.T) (*Model, func(tea.Cmd)) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "edit.db")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	m, dispatch := connectedApp(t, config.SQLiteDSN(file))
	m.relatedPreview = false
	for _, sql := range []string{
		"CREATE TABLE inventory (tenant TEXT, id INTEGER, item TEXT, price INTEGER, PRIMARY KEY(tenant, id))",
		"INSERT INTO inventory VALUES ('A', 2, 'apple', 1), ('A', 1, '東京', 2), ('B', 2, '東京', 3)",
	} {
		if _, err := m.pool.ExecuteQuery(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	dispatch(step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "inventory"}))
	m.tableview.ColumnGrid().SetCursor(0, 2)
	m.reducedMotion = false
	return m, dispatch
}

// Commit through the dialog but let the test control the page response.
func editRefresh(t *testing.T, m *Model, value string) tea.Cmd {
	t.Helper()
	typeText(m, "e"+value)
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	save := step(m, controlKey('y'))
	if save == nil {
		t.Fatal("missing edit request")
	}
	refresh := step(m, save())
	if refresh == nil || !m.tableview.Loading() || m.dialog != nil {
		t.Fatal("successful save did not start a refresh")
	}
	return refresh().(tea.BatchMsg)[0]
}

func TestEditHighlightOnlyOnSuccessfulRefresh(t *testing.T) {
	for _, scenario := range []string{"escape", "conflict", "cancel", "replace", "error", "overwritten", "filtered", "reduced"} {
		t.Run(scenario, func(t *testing.T) {
			m, dispatch := editApp(t)
			switch scenario {
			case "escape", "conflict":
				typeText(m, "e東京")
				step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
				if scenario == "escape" {
					step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
				} else {
					dispatch(step(m, controlKey('y')))
					if m.dialog == nil || !strings.Contains(m.dialog.title, "failed") {
						t.Fatal("expected unchanged-value rejection")
					}
				}
			case "cancel", "replace":
				late := editRefresh(t, m, "pear")()
				if scenario == "cancel" {
					step(m, controlKey('x'))
				}
				retry := step(m, tea.KeyPressMsg{Code: 'r'})
				dispatch(step(m, retry()))
				if step(m, late) != nil || !m.tableview.DataActive() {
					t.Fatal("superseded edit reached the retry")
				}
			default:
				if scenario == "filtered" {
					dispatch(step(m, tea.KeyPressMsg{Code: '='}))
				}
				page := editRefresh(t, m, "pear")
				switch scenario {
				case "reduced":
					m.reducedMotion = true
				case "overwritten", "error":
					sql := "UPDATE inventory SET item = 'other'"
					if scenario == "error" {
						sql = "DROP TABLE inventory"
					}
					if _, err := m.pool.ExecuteQuery(t.Context(), sql); err != nil {
						t.Fatal(err)
					}
				}
				next := step(m, page())
				if scenario == "error" {
					// Dropping a table invalidates the cached columns. A catalog
					// refresh can follow, but must not confirm the edit.
					if m.pendingEdit != nil || next != nil && !m.tableview.Loading() {
						t.Fatal("failed page retained the edit or scheduled a highlight")
					}
					dispatch(next)
					if !m.tableview.Blocked() {
						t.Fatal("expected a table error after dropping the table")
					}
				} else if next != nil {
					t.Fatal("scheduled an unexpected highlight timer")
				}
				if scenario == "reduced" && m.statusbar.View() != "cell saved" {
					t.Fatal("missing static confirmation")
				}
			}
			g, _ := m.tableview.Record()
			if m.pendingEdit != nil || g.EditHighlight != nil || m.tableview.Loading() {
				t.Fatal("edit confirmation leaked beyond its own refresh")
			}
		})
	}
}

func TestEditHighlightTimersStayWithTheirPageAndTab(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, dispatch := editApp(t)
		first := m.workspace
		page := editRefresh(t, m, "first")()
		connect := m.openConnection(m.dsn, nil)
		dispatch(bind(m.workspace, connect))
		dispatch(step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "inventory"}))
		second := m.workspace
		m.tableview.ColumnGrid().SetCursor(0, 2)
		expireSecond := step(m, editRefresh(t, m, "second")())
		expireFirst := step(m, page)
		firstMark := first.tableview.ColumnGrid().EditHighlight
		if expireFirst == nil || expireSecond == nil || firstMark == nil || second.tableview.ColumnGrid().EditHighlight == nil || m.workspace != second {
			t.Fatal("refresh did not confirm independently in each workspace")
		}
		expireNew := step(m, editRefresh(t, m, "third")())
		start := time.Now()
		step(m, expireSecond())
		if first.tableview.ColumnGrid().EditHighlight != firstMark || second.tableview.ColumnGrid().EditHighlight == nil {
			t.Fatal("an older timer cleared a newer edit or the other tab")
		}
		step(m, expireFirst())
		if first.tableview.ColumnGrid().EditHighlight != nil || second.tableview.ColumnGrid().EditHighlight == nil || m.workspace != second {
			t.Fatal("background expiry missed its owner")
		}
		m.focus(panelSidebar)
		if step(m, expireNew()) != nil || m.tableview.ColumnGrid().EditHighlight != nil || time.Since(start) != 750*time.Millisecond {
			t.Fatal("highlight did not clear once while the grid was unfocused")
		}
	})
}
