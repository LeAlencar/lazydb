package tui

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/bookmark"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/lealencar/lazydb/internal/tui/components"
)

type bookmarkStage int

const (
	bookmarkName bookmarkStage = iota
	bookmarkFolder
	bookmarkDescription
	bookmarkSave
	bookmarkReview
	bookmarkReplace
	bookmarkDelete
	bookmarkValue
	bookmarkRun
)

type bookmarkDialog struct {
	stage    bookmarkStage
	entry    bookmark.Entry
	before   string
	template *reporttemplate.Template
	values   []string
	args     []any
}

func (b *bookmarkDialog) editing() bool {
	return b.stage <= bookmarkDescription || b.stage == bookmarkValue
}

func (b *bookmarkDialog) hint(w int) string {
	switch b.stage {
	case bookmarkSave:
		return "ctrl+y save   esc cancel"
	case bookmarkReview:
		if w < 56 {
			return "↵ open F5 run ^D del esc"
		}
		return "enter open   F5 run   ctrl+d delete   esc close"
	case bookmarkReplace:
		return "ctrl+y replace  esc cancel"
	case bookmarkDelete:
		return "ctrl+y delete   esc cancel"
	case bookmarkRun:
		return "ctrl+y run   esc cancel"
	default:
		return "enter next   esc cancel"
	}
}

// A one-off URL must never acquire a saved profile's SQL, even if the URLs
// match. The built-in demo has its own namespace outside the profile hashes.
func (m *Model) bookmarkStore() (bookmark.Store, bool) {
	store, problem := m.bookmarkSource()
	if problem != "" {
		m.notify("Query bookmarks", problem)
	}
	return store, problem == ""
}

func (m Model) bookmarkSource() (bookmark.Store, string) {
	path, err := config.Path()
	if err != nil || m.pool == nil {
		return bookmark.Store{}, "Connect first and check the config directory."
	}
	if m.dsn == db.DemoDSN && m.profileName == "" {
		return bookmark.New(path, "demo"), ""
	}
	identity := clientProfileKey(m.clientName, m.profileName)
	target := m.targetKey()
	if m.dsn == db.DemoDSN {
		// An environment-backed profile can also point at the demo.
		target = fmt.Sprintf("demo:%x", sha256.Sum256([]byte(identity)))
	}
	if i, err := m.cfg.Find(m.profileName); err != nil || m.cfg.Connections[i].Validate() != nil || target == "" {
		return bookmark.Store{}, "Open a saved profile or the demo to use bookmarks."
	}
	return bookmark.New(path, target), ""
}

func (m Model) bookmarkProfile() string {
	if m.dsn == db.DemoDSN && m.profileName == "" {
		return "demo"
	}
	if m.profileName == "" {
		return m.statusbar.Connection()
	}
	if m.clientName != "" {
		return m.clientLabel()
	}
	return render.Cell(m.profileName)
}

func (m *Model) openBookmarks() tea.Cmd {
	store, ok := m.bookmarkStore()
	if !ok {
		return nil
	}
	p := &switcher{title: "Query bookmarks · " + m.bookmarkProfile(), source: []paletteEntry{}, loading: true}
	m.picker = p
	m.beginWork(searchWork)
	return request(m.session, 5*time.Second, func(ctx context.Context) tea.Msg {
		rows, err := store.List(ctx)
		if err != nil {
			return pickerResult{target: p, failed: true, note: err.Error()}
		}
		result := pickerResult{target: p}
		if len(rows) == 0 {
			result.note = "Ctrl+K → Save query bookmark"
		}
		for _, e := range rows {
			title := e.Name
			if e.Folder != "" {
				title += "   ·   " + e.Folder
			}
			result.entries = append(result.entries, paletteEntry{
				title: render.Cell(title), detail: render.Cell(e.Description),
				action: "review-bookmark", bookmark: &e,
			})
		}
		return result
	})
}

const bookmarkDisclosure = "Save plain text SQL and details in local bookmarks.db. Keep secrets out."

func (m *Model) saveBookmark() tea.Cmd {
	if _, ok := m.bookmarkStore(); !ok {
		return nil
	}
	query := m.queryeditor.SQL()
	if _, err := bookmark.Template(query); err != nil {
		m.notify("Save query bookmark", err.Error())
		return nil
	}
	b := &bookmarkDialog{entry: bookmark.Entry{SQL: query}}
	m.dialog = &dialog{mode: bookmarkMode, bookmark: b}
	return m.bookmarkField(bookmarkName, "Name", "unique in this profile", bookmarkDisclosure)
}

func (m *Model) bookmarkField(stage bookmarkStage, label, placeholder, note string) tea.Cmd {
	d := m.dialog
	d.bookmark.stage = stage
	d.offset, d.title, d.input = 0, label, newInput(placeholder)
	d.lines = []string{note, m.bookmarkProfile()}
	return d.input.Focus()
}

func (m *Model) reviewBookmark(e bookmark.Entry) {
	t, err := bookmark.Template(e.SQL)
	if err != nil {
		m.notify("Query bookmark", err.Error())
		return
	}
	b := &bookmarkDialog{entry: e, template: t}
	m.dialog = &dialog{mode: bookmarkMode, bookmark: b}
	m.showBookmark(bookmarkReview, "Query bookmark")
}

func (m *Model) showBookmark(stage bookmarkStage, title string) {
	d := m.dialog
	b := d.bookmark
	b.stage = stage
	d.offset, d.title = 0, title
	d.lines = nil
	switch stage {
	case bookmarkSave:
		d.lines = append(d.lines, bookmarkDisclosure, "")
	case bookmarkReplace:
		d.lines = append(d.lines, "This will discard the current draft. Esc keeps it.", "")
	case bookmarkDelete:
		d.lines = append(d.lines, "Remove this local bookmark? The draft will stay open.", "")
	}
	d.lines = append(d.lines, components.Title(render.Cell(b.entry.Name)), "Profile  "+m.bookmarkProfile())
	if b.entry.Folder != "" {
		d.lines = append(d.lines, "Folder   "+render.Cell(b.entry.Folder))
	}
	if b.entry.Description != "" {
		d.lines = append(d.lines, render.Cell(b.entry.Description))
	}
	d.lines = append(d.lines, "")
	d.lines = append(d.lines, m.sqlPreviewLines(b.entry.SQL)...)
	if stage == bookmarkReview {
		d.lines = append(d.lines, "", components.Muted("F5 runs read-only and keeps your draft."))
	}
}

func (m *Model) bookmarkInput(msg tea.Msg, key string) (tea.Cmd, bool) {
	d := m.dialog
	b := d.bookmark
	if b.editing() {
		switch v := msg.(type) {
		case tea.PasteMsg:
			// The single-line widget would silently flatten or drop controls.
			if !utf8.ValidString(v.Content) || strings.IndexFunc(v.Content, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
				d.offset, d.lines = 0, []string{"Paste one printable line."}
				return nil, true
			}
		case tea.KeyPressMsg:
			if key == "enter" {
				return m.advanceBookmark(d.input.Value()), true
			}
		}
		return nil, false
	}
	switch b.stage {
	case bookmarkReview:
		switch key {
		case "enter":
			b.before = m.queryeditor.SQL()
			if b.before != "" && b.before != b.entry.SQL {
				m.showBookmark(bookmarkReplace, "Replace SQL draft?")
				return nil, true
			}
			return m.loadBookmark(), true
		case "ctrl+d":
			m.showBookmark(bookmarkDelete, "Delete bookmark?")
			return nil, true
		case "f5":
			return m.promptBookmarkValue(), true
		}
	case bookmarkReplace:
		if key == "ctrl+y" {
			return m.loadBookmark(), true
		}
	case bookmarkSave, bookmarkDelete:
		if key == "ctrl+y" {
			return m.writeBookmark(), true
		}
	case bookmarkRun:
		if key == "ctrl+y" {
			return m.runBookmark(), true
		}
	}
	return nil, false // shared dialog scrolling
}

func (m *Model) advanceBookmark(value string) tea.Cmd {
	d := m.dialog
	b := d.bookmark
	var err error
	switch b.stage {
	case bookmarkName:
		if err = bookmark.ValidateName(value); err == nil {
			b.entry.Name = value
			return m.bookmarkField(bookmarkFolder, "Folder", "optional · e.g. Sales/Monthly", "Separate folders with /.")
		}
	case bookmarkFolder:
		if err = bookmark.ValidateFolder(value); err == nil {
			b.entry.Folder = value
			return m.bookmarkField(bookmarkDescription, "Description", "optional", "What does this query answer?")
		}
	case bookmarkDescription:
		b.entry.Description = value
		if err = b.entry.Validate(); err == nil {
			m.showBookmark(bookmarkSave, "Save bookmark?")
			return nil
		}
	case bookmarkValue:
		p := b.template.Parameters[len(b.values)]
		if _, ok := p.Parse(value); ok {
			b.values = append(b.values, p.Name+"="+value)
			return m.promptBookmarkValue()
		}
		err = fmt.Errorf("Invalid %s for %s. Try again.", p.Type, p.Name)
	}
	d.offset, d.lines = 0, []string{err.Error()}
	return nil
}

func (m *Model) loadBookmark() tea.Cmd {
	b := m.dialog.bookmark
	m.dialog = nil
	if m.queryeditor.SQL() != b.before || !m.queryeditor.ReplaceDraft(b.entry.SQL) {
		m.notify("Query bookmark", "Could not replace the exact draft. Your editor is unchanged.")
		return nil
	}
	return m.move("j")
}

func (m *Model) writeBookmark() tea.Cmd {
	store, ok := m.bookmarkStore()
	if !ok {
		return nil
	}
	d := m.dialog
	entry, write := d.bookmark.entry, store.Save
	d.title = "Save bookmark"
	if d.bookmark.stage == bookmarkDelete {
		d.title, write = "Delete bookmark", store.Delete
	}
	d.mode, d.offset, d.lines = savingDialog, 0, []string{"Updating bookmarks…"}
	return request(m.session, 5*time.Second, func(ctx context.Context) tea.Msg {
		return dialogResult{owner: d, err: write(ctx, entry)}
	})
}
