package contract

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

const MaxBytes = 64 << 10

var types = []string{"text", "integer", "number", "boolean", "date", "binary"}

// Types lists the logical types available in version 1 contracts.
func Types() []string { return slices.Clone(types) }

// Load reads only an explicitly selected local file. Neither file system
// errors nor decoder errors are safe to return to an agent.
func Load(path string) (*Contract, error) {
	unreadable := errors.New("--contract requires a regular local JSON file up to 64 KiB without symlinks")
	if path == "" || path == "-" || strings.Contains(path, "://") || strings.HasPrefix(filepath.ToSlash(path), "//") {
		return nil, unreadable
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxBytes {
		return nil, unreadable
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, unreadable
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, unreadable
	}
	raw, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil || len(raw) > MaxBytes {
		return nil, unreadable
	}
	return parse(raw)
}

func parse(raw []byte) (*Contract, error) {
	c := &Contract{maxRows: math.MaxInt}
	var version int
	var columns []json.RawMessage
	if !utf8.Valid(raw) || !json.Valid(raw) || !object(raw, map[string]any{
		"version": &version, "columns": &columns, "min_rows": &c.minRows, "max_rows": &c.maxRows,
	}) || version != 1 || len(columns) == 0 {
		return nil, errors.New("expected a version 1 JSON contract with ordered columns and optional min_rows and max_rows")
	}
	if c.minRows < 0 || c.minRows > c.maxRows {
		return nil, errors.New("contract requires 0 <= min_rows <= max_rows")
	}
	for i, raw := range columns {
		var col column
		fields := map[string]any{"label": &col.label, "types": &col.types, "nullable": &col.nullable}
		if !object(raw, fields) || len(fields) != 0 || len(col.types) == 0 {
			return nil, fmt.Errorf("contract column %d requires label, nonempty types and nullable", i+1)
		}
		for j, typ := range col.types {
			if !slices.Contains(types, typ) || slices.Contains(col.types[:j], typ) {
				return nil, fmt.Errorf("contract column %d requires distinct types from %s", i+1, strings.Join(types, ", "))
			}
		}
		c.columns = append(c.columns, col)
	}
	return c, nil
}

// The whole document has passed json.Valid. Decode exact keys once, leaving
// absent fields in the map. Struct decoding would fold case and allow a
// duplicate to silently override an earlier constraint.
func object(raw []byte, fields map[string]any) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return false
	}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		var value json.RawMessage
		if err != nil || !ok || fields[name] == nil || d.Decode(&value) != nil ||
			bytes.Equal(value, []byte("null")) || json.Unmarshal(value, fields[name]) != nil {
			return false
		}
		delete(fields, name)
	}
	return true
}
