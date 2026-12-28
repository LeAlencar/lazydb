package tui

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/render"
)

// The zero version means the path was absent. Compare bytes as well as
// identity and metadata, even on filesystems with coarse timestamps.
type sqlFile struct {
	info os.FileInfo
	hash [sha256.Size]byte
	crlf bool
}

func (v sqlFile) matches(other sqlFile) bool {
	if v.info == nil || other.info == nil {
		return v.info == nil && other.info == nil
	}
	return os.SameFile(v.info, other.info) && v.info.ModTime().Equal(other.info.ModTime()) &&
		v.info.Mode() == other.info.Mode() && v.hash == other.hash
}

var (
	errSQLFile = errors.New("Check the path and permissions. Use a regular file, without a symlink.")
	errSQLSize = errors.New("Use a SQL file of at most 1 MiB.")
	errSQLText = errors.New("Use UTF-8, spaces instead of tabs and at most 10,000 lines.")
)

func readSQLFile(path string) (sqlFile, string, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return sqlFile{}, "", nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return sqlFile{}, "", errSQLFile
	}
	f, err := os.Open(path)
	if err != nil {
		return sqlFile{}, "", errSQLFile
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return sqlFile{}, "", errSQLFile
	}
	data, err := io.ReadAll(io.LimitReader(f, maxEditorBytes+1))
	if err != nil {
		return sqlFile{}, "", errSQLFile
	}
	if len(data) > maxEditorBytes {
		return sqlFile{}, "", errSQLSize
	}
	raw := string(data)
	sql := strings.ReplaceAll(raw, "\r\n", "\n")
	return sqlFile{info: info, hash: sha256.Sum256(data), crlf: raw != sql}, sql, nil
}

// Stage a complete private file beside the destination. Check the exact
// version again after staging and use an exclusive link for a new path.
func writeSQLFile(ctx context.Context, path, sql string, expected sqlFile, crlf bool) (version sqlFile, conflict bool, err error) {
	if crlf {
		sql = strings.ReplaceAll(sql, "\n", "\r\n")
	}
	if len(sql) > maxEditorBytes {
		return sqlFile{}, false, errSQLSize
	}
	current, _, err := readSQLFile(path)
	if err != nil || !expected.matches(current) {
		return current, err == nil, err
	}
	hash := sha256.Sum256([]byte(sql))
	if current.info != nil && current.hash == hash {
		return current, false, nil
	}
	if current.info != nil && current.info.Mode().Perm()&0200 == 0 {
		return sqlFile{}, false, errSQLFile
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".lazydb-sql-*")
	if err != nil {
		return sqlFile{}, false, errSQLFile
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(sql)
	if err == nil {
		err = tmp.Sync()
	}
	info, statErr := tmp.Stat()
	if closeErr := tmp.Close(); err != nil || statErr != nil || closeErr != nil {
		return sqlFile{}, false, errSQLFile
	}
	current, _, err = readSQLFile(path)
	if err != nil || !expected.matches(current) {
		return current, err == nil, err
	}
	if ctx.Err() != nil {
		return sqlFile{}, false, ctx.Err()
	}
	if current.info == nil {
		err = os.Link(tmp.Name(), path)
	} else {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		return sqlFile{}, false, errSQLFile
	}
	return sqlFile{info: info, hash: hash, crlf: crlf}, false, nil
}

type sqlFilePrompt struct {
	open    bool
	path    string
	version sqlFile
}

type sqlFileResult struct {
	owner    *dialog
	version  sqlFile
	sql      string
	conflict bool
	err      error
}

func (m *Model) promptPath(open bool) tea.Cmd {
	title := "Save SQL file as"
	if open {
		title = "Open SQL file"
	}
	d := &dialog{mode: sqlPathDialog, title: title, input: newInput("path to file.sql"),
		lines: []string{"Enter a local path.", m.label()}, file: &sqlFilePrompt{open: open}}
	m.dialog = d
	return d.input.Focus()
}

func (m *Model) pathInput(msg tea.Msg, key string) (tea.Cmd, bool) {
	d := m.dialog
	if p, ok := msg.(tea.PasteMsg); ok {
		if !utf8.ValidString(p.Content) || strings.IndexFunc(p.Content, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			d.lines = []string{"Paste one printable path."}
			return nil, true
		}
	}
	if key != "enter" {
		return nil, false
	}
	name := d.input.Value()
	path, err := filepath.Abs(name)
	if err != nil || strings.TrimSpace(name) == "" {
		d.lines = []string{"Enter a valid path."}
		return nil, true
	}
	for _, b := range m.buffers {
		if b.path == path {
			if d.file.open {
				m.dialog = nil
				return m.selectBuffer(b), true
			}
			if b != m.sqlBuffer {
				d.lines = []string{"Already open in " + b.label() + ". Choose another path."}
				return nil, true
			}
		}
	}
	if !d.file.open {
		return m.saveSQLFile(path, sqlFile{}), true
	}
	d.mode, d.file.path, d.lines = savingDialog, path, []string{"Reading SQL file…"}
	return request(m.session, 10*time.Second, func(context.Context) tea.Msg {
		version, sql, err := readSQLFile(path)
		if err == nil && version.info == nil {
			err = errSQLFile
		}
		return sqlFileResult{owner: d, version: version, sql: sql, err: err}
	}), true
}

func (m *Model) saveSQLFile(path string, expected sqlFile) tea.Cmd {
	d := &dialog{mode: savingDialog, title: "Save SQL file", lines: []string{"Checking destination…"}, file: &sqlFilePrompt{path: path, version: expected}}
	m.dialog = d
	sql, crlf := m.queryeditor.SQL(), m.file.crlf
	return request(m.session, 10*time.Second, func(ctx context.Context) tea.Msg {
		version, conflict, err := writeSQLFile(ctx, path, sql, expected, crlf)
		return sqlFileResult{owner: d, version: version, sql: sql, conflict: conflict, err: err}
	})
}

func (m *Model) finishSQLFile(msg sqlFileResult) tea.Cmd {
	d := m.dialog
	if d == nil || d != msg.owner {
		return nil
	}
	path := d.file.path
	switch {
	case msg.err != nil:
		m.notify(d.title, msg.err.Error())
	case msg.conflict:
		reason := "File already exists."
		if d.file.version.info != nil {
			reason = "File changed on disk."
		}
		if msg.version.info == nil {
			reason = "File removed. Recreate?"
		}
		d.mode, d.title, d.file.version = sqlOverwriteDialog, "Overwrite SQL file?", msg.version
		d.lines = []string{reason, "From " + m.label(), "To " + render.Cell(path)}
	case d.file.open:
		b := m.addBuffer(msg.sql)
		if b == nil {
			m.notify(d.title, errSQLText.Error())
			return nil
		}
		b.path, b.clean, b.file = path, msg.sql, msg.version
		m.dialog = nil
		return m.selectBuffer(b)
	default:
		m.path, m.clean, m.file = path, msg.sql, msg.version
		m.dialog = nil
		m.statusbar.SetStatus("Saved " + m.label())
	}
	return nil
}
