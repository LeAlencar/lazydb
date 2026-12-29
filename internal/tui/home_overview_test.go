package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/activity"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/receipts"
)

func TestHomeOverviewStarredClients(t *testing.T) {
	cfg := clientFixture(t)
	cfg.Home, cfg.History = true, false
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	m, drive := configuredApp(t, cfg, "")
	key := bookmarkKeys(m, drive)
	key(tea.KeyDown, controlKey('s'), "f")
	saved, err := config.Load()
	if err != nil || !saved.Clients[1].Favorite || saved.Clients[0].Favorite || saved.ActiveConnIndex != 0 ||
		m.hasTarget() || len(m.home.matches) != 1 || m.home.matches[0].client != "South" {
		t.Fatal("star did not preserve the exact selected client", err)
	}
	key(tea.KeyEscape)
	if m.home.row != 1 {
		t.Fatal("lost profile cursor")
	}
	key("f", controlKey('s'))
	if len(m.home.matches) != 0 || !strings.Contains(checkFrame(t, m, 32, 12), "stars a client") {
		t.Fatal("unstar did not update the list")
	}
	key(tea.KeyEscape, tea.KeyUp, controlKey('s'), "f")
	if !strings.Contains(checkFrame(t, m, 80, 24), "* PROD North / warehouse") || m.cancelConnect != nil {
		t.Fatal("guard lost or connected before explicit selection")
	}
	key(tea.KeyEnter)
	if m.home != nil || m.clientName != "North" || !m.production || m.pool == nil || m.queryeditor.Results() != nil {
		t.Fatal("starred profile did not open its guarded workspace")
	}
	// A stale browser must not overwrite an external client change.
	saved.Clients[0].Name = "Renamed"
	if err := config.Save(saved); err != nil {
		t.Fatal(err)
	}
	key(controlKey('b'), "0", controlKey('s'))
	after, err := config.Load()
	if err != nil || after.Clients[0].Name != "Renamed" || m.home.note == "" || !cfg.Clients[0].Favorite {
		t.Fatal("overwrote external change", err)
	}
}

func TestHomeOverviewFocusAndSizes(t *testing.T) {
	cfg := &config.Config{Home: true}
	for i := range 1200 {
		name := fmt.Sprintf("東京-%04d-👩‍💻", i)
		cfg.Clients = append(cfg.Clients, config.Client{Name: fmt.Sprintf("Café-%04d", i), Profiles: []string{name}, Favorite: i%2 == 0})
		cfg.Connections = append(cfg.Connections, config.Connection{Name: name, Env: "PRIVATE_DSN", Production: true})
	}
	m, drive := plainApp(t, cfg, "")
	key := bookmarkKeys(m, drive)
	key(tea.KeyEnd, "f", tea.KeyEnd)
	checkCues(t, m, panelSidebar, "[f] Starred 600", "Pending off", "Reports off", "* PROD", "東京", "600/600")
	key("/1198")
	if len(m.home.matches) != 1 || m.home.matches[0].value != "東京-1198-👩‍💻" || m.hasTarget() {
		t.Fatal("lost identity in the long list")
	}
	key(tea.KeyEscape, tea.KeyEscape)
	if m.home.row != 1199 {
		t.Fatal("overview replaced the original selection")
	}
	m.mouseEnabled = true
	for _, width := range []int{32, 33, 56, 73, 74, 80, 160} {
		frame := checkFrame(t, m, width, 12)
		for y, line := range strings.Split(frame, "\n") {
			if left, _, ok := strings.Cut(line, "p Pending"); ok {
				key(tea.MouseClickMsg{Button: tea.MouseLeft, X: ansi.StringWidth(left), Y: y})
				break
			}
		}
		if m.home.shortcut != "p" || !strings.Contains(checkFrame(t, m, width, 12), "Activity is off") {
			t.Fatalf("missed summary at width %d\n%s", width, frame)
		}
		key(tea.KeyEscape)
	}
}

func TestHomeOverviewDraftReview(t *testing.T) {
	m, drive := demoApp(t)
	key := bookmarkKeys(m, drive)
	m.production = true
	key(":", controlKey('r'), "SELECT 'private literal'")
	first := m.sqlBuffer
	first.path = "/private/draft.sql"
	submit := step(m, tea.KeyPressMsg{Code: tea.KeyF5})
	key(controlKey('b'), "a", "SELECT 'other draft'")
	drive(submit)
	other := m.sqlBuffer
	key(controlKey('b'), "0p")
	frame := checkFrame(t, m, 32, 12)
	if !strings.Contains(frame, "Draft 1") || strings.Contains(frame, "private") || strings.Contains(frame, "SELECT") || strings.Contains(frame, "draft.sql") {
		t.Fatal(frame)
	}
	key(tea.KeyEscape, tea.KeyEscape)
	if m.home != nil || m.sqlBuffer != other || m.activePanel != panelQuery || first.review == "" {
		t.Fatal("browsing reviews moved the editor")
	}
	key(controlKey('b'), "0p", tea.KeyEnter)
	if m.home != nil || m.sqlBuffer != first || m.dialog == nil || m.dialog.mode != runDialog || m.dialog.sql != "SELECT 'private literal'" || m.cancelQuery != nil {
		t.Fatal("did not resume the original confirmation")
	}
}

func TestHomeOverviewReceiptsAndLateReplies(t *testing.T) {
	cfg := clientFixture(t)
	cfg.Home, cfg.History, cfg.HomeReceipts = true, false, true
	file := filepath.Join(t.TempDir(), "private-output.csv")
	if err := os.WriteFile(file, []byte("private-row"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"warehouse", "local"} {
		truncated := name == "local"
		status := "complete"
		if truncated {
			status = "incomplete"
		}
		result := export.Summary{Files: []string{file}, Truncated: truncated, Metadata: &export.Metadata{
			Scope: "query_result", Completeness: status, MaskedColumns: []int{}, OutputTruncated: truncated,
		}}
		if err := receipts.Save(t.Context(), 10, name, false, name+"-sales", result, map[string]string{file: "csv"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	m, drive := configuredApp(t, cfg, "")
	key := bookmarkKeys(m, drive)
	key("r", tea.KeyEnter)
	frame := checkFrame(t, m, 80, 24)
	if !strings.Contains(frame, "local-sales") || !strings.Contains(frame, "truncated") || !strings.Contains(frame, "lazydb receipts list") ||
		strings.Contains(frame, "private") || strings.Contains(frame, "SELECT") || m.hasTarget() {
		t.Fatal(frame)
	}
	key(tea.KeyEscape, tea.KeyEscape, tea.KeyEnter)
	key(controlKey('b'))
	late := step(m, tea.KeyPressMsg{Code: '0', Text: "0"})
	key("r", "/warehouse")
	if late == nil || !strings.Contains(checkFrame(t, m, 32, 12), "loading") {
		t.Fatal("read blocked navigation")
	}
	drive(late)
	if len(m.home.matches) != 1 || len(m.home.items) != 1 || m.home.filter != "warehouse" || m.home.items[0].detail != "complete" {
		t.Fatal("mixed clients or lost the filter")
	}
	key(tea.KeyEscape, tea.KeyEscape, tea.KeyEscape, controlKey('b'))
	late = step(m, tea.KeyPressMsg{Code: '0', Text: "0"})
	msg := late()
	key(tea.KeyTab)
	cfg.Clients[0].Name = "Moved"
	key(tea.KeyLeft, "r")
	drive(step(m, msg))
	if m.home.overview.reports.status != "unavailable" || len(m.home.items) != 0 {
		t.Fatal("pinned tab accepted results for the previous owner")
	}
}

func TestHomeOverviewOptInsAndFailure(t *testing.T) {
	cfg := &config.Config{Home: true}
	t.Setenv(activity.Environment, "")
	m, drive := plainApp(t, cfg, "")
	key := bookmarkKeys(m, drive)
	path, _ := config.Path()
	dir := filepath.Dir(path)
	for _, name := range []string{"activity", "report-history"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	key(tea.KeyEscape)
	t.Setenv(activity.Environment, "1")
	cfg.HomeReceipts = true
	key("H", "p")
	checkCues(t, m, panelSidebar, "No pending reviews", "Reports none")
	for _, name := range []string{"activity/requests.db", "report-history/receipts.db", "history.db"} {
		file := filepath.Join(dir, name)
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Fatal("overview initialized a store", name)
		}
		if err := os.WriteFile(file, []byte("private corrupt history"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	key(tea.KeyEscape, tea.KeyEscape, "H", "p")
	checkCues(t, m, panelSidebar, "Activity unavailable", "Reports unavailable")
	key(tea.KeyEscape, tea.KeyEscape)
	cfg.HomeReceipts = false
	t.Setenv(activity.Environment, "0")
	if cmd := step(m, tea.KeyPressMsg{Code: 'H', Text: "H"}); cmd != nil {
		t.Fatal("requested disabled sources")
	}
	checkCues(t, m, panelSidebar, "Pending off", "Reports off")
}

func TestHomeOverviewReviewNoticeAndPartialOutcomes(t *testing.T) {
	t.Setenv(activity.Environment, "1")
	m, drive := plainApp(t, &config.Config{Home: true}, "")
	key := bookmarkKeys(m, drive)
	n := activity.Notice{ShortID: "ABCDEFGH", Time: time.Now(), Status: "denied"}
	o := m.home.overview
	o.pending = homePending(activity.Overview{Reviews: []activity.Notice{n}}, nil)
	o.reports = homeOutcomes([]activity.Notice{n}, nil, true)
	key("p", tea.KeyEnter)
	checkCues(t, m, panelSidebar, "Pending review", "Call ABCDEFGH", "lazydb activity")
	key(tea.KeyEscape, "r")
	checkCues(t, m, panelSidebar, "denied*", "partial", "MCP", "denied")
	key(tea.KeyEnter, tea.KeyEscape, tea.KeyEscape)
	if m.home == nil || m.home.parent != nil || m.hasTarget() {
		t.Fatal("opening summary details changed the target")
	}
}
