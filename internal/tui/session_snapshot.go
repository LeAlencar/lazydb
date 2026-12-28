package tui

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/sshtunnel"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

func dsnID(dsn string) string {
	if dsn == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(dsn))
	return hex.EncodeToString(sum[:])
}

// Names alone can be reused, or an environment variable can change. Compare
// the resolved target and SSH route before starting any connection command.
func sessionTarget(name, dsn string, ssh *sshtunnel.Config) string {
	if strings.TrimSpace(dsn) == "" || dsn == db.DemoDSN {
		return ""
	}
	if scheme, encoded, ok := strings.Cut(dsn, ":"); ok && (strings.EqualFold(scheme, "sqlite") || strings.EqualFold(scheme, "duckdb")) {
		path, err := url.PathUnescape(strings.TrimPrefix(encoded, "//"))
		if err != nil || path == "" {
			return ""
		}
		if strings.HasPrefix(path, "/") && filepath.VolumeName(path[1:]) != "" {
			path = path[1:]
		}
		path, err = filepath.Abs(path)
		if err != nil {
			return ""
		}
		dsn = strings.ToLower(scheme) + ":" + (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()
	}
	route := ""
	if ssh != nil {
		route = ssh.User + "@" + ssh.Address() + "\x00" + ssh.KnownHosts
	}
	return dsnID(name + "\x00" + route + "\x00" + dsn)
}

// Free-form SQL and filter operands still require explicit consent. Reject
// recognizable connection strings and command options even in opted-in text.
var connectionText = regexp.MustCompile(`(?i)://|sqlite:|duckdb:|--[a-z][\w-]*(?:=|\s)|\b(?:host|user|password|pwd|dbname|port|sslmode|dsn|lazydb_dsn)\s*=|\bpassword\s+['"]`)

func sessionName(s string) bool {
	return len(s) <= 512 && config.ValidateConnectionName(s) == nil && !connectionText.MatchString(s)
}

func sessionText(s, password string) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0) && !connectionText.MatchString(s) &&
		(password == "" || !strings.Contains(s, password))
}

// Preserve all predicates together or leave the table selected for manual
// opening. In particular, never serialize a value obtained from a result.
func (t *savedTable) allowFilters(allowValues bool, password string) bool {
	if len(t.Filters) > 32 {
		return false
	}
	budget := maxFilterBytes
	for _, f := range t.Filters {
		if !f.UserInput || !sessionName(f.Column) || !slices.ContainsFunc(filterOperators, func(o filterOperator) bool { return f.Op == o.op }) {
			return false
		}
		budget -= len(f.Column) + len(f.Value)
		if budget < 0 || len(f.Values) > 100 || !sessionText(f.Value, password) {
			return false
		}
		if f.Null || f.Op == db.OpNotNull {
			if f.Value != "" || len(f.Values) != 0 {
				return false
			}
			continue
		}
		if !allowValues {
			return false
		}
		for _, value := range f.Values {
			budget -= len(value)
			if budget < 0 || !sessionText(value, password) {
				return false
			}
		}
	}
	return true
}

func (t *savedTable) sanitize(allowValues bool, password string) {
	if !sessionName(t.Pin) {
		t.Pin = ""
	}
	if !sessionName(t.Sort) {
		t.Sort, t.Desc = "", false
	}
	if t.Tab < tableview.TabData || t.Tab > tableview.TabLinks {
		t.Tab = tableview.TabData
	}
	if t.SelectOnly || !t.allowFilters(allowValues, password) {
		t.Filters, t.SelectOnly = nil, true
	}
}

func (w *workspace) snapshot(opts config.Session) savedTab {
	tab := savedTab{
		Profile: w.profileName, Target: w.targetKey(),
		Panel: w.activePanel, ShowQuery: w.showQuery, FullQuery: w.fullQuery,
		HideExplorer: w.hideExplorer, Zoomed: w.zoomed, Width: w.customWidth, Height: w.customHeight,
	}
	var password string
	if u, err := url.Parse(w.dsn); err == nil {
		password, _ = u.User.Password()
	}
	if opts.Drafts {
		if sql := w.queryeditor.SQL(); len(sql) <= maxDraftBytes && sessionText(sql, password) {
			tab.Draft = sql
		}
	}
	if w.restoreTable != nil {
		table := *w.restoreTable
		tab.Table = &table
	} else if sessionName(w.tableview.Schema()) && sessionName(w.tableview.TableName()) {
		view := w.tableview.Bookmark()
		tab.Table = &savedTable{
			Schema: w.tableview.Schema(), Name: w.tableview.TableName(), Tab: w.tableview.ActiveTab(),
			Sort: view.Query.Sort, Desc: view.Query.Desc, Pin: view.Pin, Filters: view.Query.Filters,
		}
	}
	if tab.Table != nil {
		tab.Table.sanitize(opts.FilterValues, password)
	}
	return tab
}

// SaveSession is called only on a clean terminal exit. Explicit targets and
// runs that never opened a profile leave the previous session untouched.
func (m Model) SaveSession() error {
	if m.sessionPath == "" || !m.cfg.Session.Enabled {
		return nil
	}
	// A failed or cancelled lookup must not overwrite the last session.
	if !m.openedProfile && !slices.ContainsFunc(m.tabs, func(w *workspace) bool { return w.secretID != "" }) {
		return nil
	}
	s := savedSession{Version: sessionVersion, SavedAt: time.Now().UTC()}
	for _, w := range m.tabs {
		if w.profileName == "" || w.dsn == db.DemoDSN || m.pinned(w) {
			continue
		}
		if _, ok := m.savedProfile(w.profileName); !ok {
			continue
		}
		if len(s.Tabs) == maxSessionTabs {
			if w != m.workspace {
				continue
			}
			s.Tabs = s.Tabs[:maxSessionTabs-1]
		}
		tab := w.snapshot(m.cfg.Session)
		if tab.Target == "" {
			continue
		}
		if w == m.workspace {
			s.Current = len(s.Tabs)
		}
		s.Tabs = append(s.Tabs, tab)
	}
	return writeSession(m.sessionPath, s)
}
