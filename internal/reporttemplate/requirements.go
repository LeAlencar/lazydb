package reporttemplate

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/BurntSushi/toml"
)

const (
	MaxRequirements     = 256
	maxRequirementBytes = 64 << 10
)

// Requirement names a visible source column, independently of result labels
// and masks. No part of the declaration becomes SQL.
type Requirement struct {
	Schema, Table, Column, Type string
}

// Requirements is opt-in. Discovery, offline planning and report execution
// have no dependency on this file.
func (t *Template) Requirements() ([]Requirement, error) {
	if !ValidName(t.Name) {
		return nil, errors.New("invalid report name")
	}
	dir, err := directory()
	if err != nil {
		return nil, err
	}
	unreadable := errors.New("expected a regular reports/NAME.requirements.toml file up to 64 KiB")
	f, err := openDefinition(dir, t.Name+".requirements.toml", unreadable, unreadable)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxRequirementBytes+1))
	if err != nil || len(raw) > maxRequirementBytes {
		return nil, unreadable
	}
	return parseRequirements(string(raw))
}

func parseRequirements(raw string) ([]Requirement, error) {
	// Maps preserve exact keys. Case-insensitive struct decoding could let
	// a second spelling silently replace a reviewed identifier.
	var spec map[string][]map[string]string
	_, err := toml.Decode(raw, &spec)
	rows := spec["require"]
	if err != nil || len(spec) != 1 || len(rows) == 0 || len(rows) > MaxRequirements {
		return nil, fmt.Errorf("expected 1–%d [[require]] entries with schema, table, column and optional type", MaxRequirements)
	}
	valid := func(s string) bool {
		return strings.TrimSpace(s) != "" && !strings.ContainsFunc(s, unicode.IsControl)
	}
	seen := make(map[[3]string]bool)
	requirements := make([]Requirement, len(rows))
	for i, row := range rows {
		r := Requirement{Schema: row["schema"], Table: row["table"], Column: row["column"], Type: row["type"]}
		_, typed := row["type"]
		key := [3]string{r.Schema, r.Table, r.Column}
		if !valid(r.Schema) || !valid(r.Table) || !valid(r.Column) || seen[key] ||
			typed && (!valid(r.Type) || len(row) != 4) || !typed && len(row) != 3 {
			return nil, fmt.Errorf("invalid or duplicate report requirement %d, use schema, table, column and optional type", i+1)
		}
		seen[key] = true
		requirements[i] = r
	}
	return requirements, nil
}
