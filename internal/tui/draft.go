package tui

import (
	"errors"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/config"
)

// NewWithDraft starts an explicit browser session with an unsaved copy.
// As in NewWithDSN, an empty DSN means the caller selected a saved profile.
func NewWithDraft(cfg *config.Config, dsn, path string, in io.Reader) (Model, error) {
	sql, err := readDraft(path, in)
	if err != nil {
		return Model{}, err
	}
	m := NewWithDSN(cfg, dsn)
	if !m.hasTarget() {
		m.Close()
		return Model{}, errors.New("cannot open the selected draft profile, check its connection settings")
	}
	// Even an exact copy of DemoQuery must wait for a human submission.
	// Disable automatic startup before Init can request the catalog.
	m.demoStartup, m.clean = false, ""
	if !m.queryeditor.ReplaceDraft(sql) {
		m.Close()
		return Model{}, errSQLText
	}
	m.showQuery = true
	m.focus(panelQuery)
	m.snapLayout()
	return m, nil
}

func readDraft(path string, in io.Reader) (string, error) {
	var sql string
	if path != "" {
		file, text, err := readSQLFile(path)
		if err != nil {
			return "", err
		}
		if file.info == nil {
			return "", errSQLFile
		}
		sql = text
	} else {
		data, err := io.ReadAll(io.LimitReader(in, maxEditorBytes+1))
		if err != nil {
			return "", errors.New("cannot read SQL draft from stdin")
		}
		if len(data) > maxEditorBytes {
			return "", errSQLSize
		}
		sql = strings.ReplaceAll(string(data), "\r\n", "\n")
	}
	sql = strings.TrimPrefix(sql, "\ufeff")
	if strings.TrimSpace(sql) == "" {
		return "", errors.New("provide a nonempty SQL draft")
	}
	if !utf8.ValidString(sql) || strings.Count(sql, "\n") >= 10_000 {
		return "", errSQLText
	}
	for _, r := range sql {
		if r != '\n' && (unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control, unicode.Zl, unicode.Zp)) {
			return "", errors.New("use spaces and ordinary line breaks without terminal or bidirectional controls in the SQL draft")
		}
	}
	return sql, nil
}
