package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/spf13/pflag"
)

var errProfileImportUsage = errors.New("use connections import --file FILE (--dry-run | --apply) with optional --json or --format table|json. Use --file - for stdin")

func (o options) validateProfileImport(f *pflag.FlagSet) error {
	invalid := false
	f.Visit(func(flag *pflag.Flag) {
		switch flag.Name {
		case "file", "dry-run", "apply", "json", "format":
		default:
			invalid = true
		}
	})
	if invalid || f.NArg() != 2 || strings.TrimSpace(o.file) == "" || o.file != "-" && strings.HasPrefix(o.file, "-") ||
		f.Changed("dry-run") == f.Changed("apply") || !o.dryRun && !o.apply ||
		f.Changed("format") && o.format != "json" && (o.format != "table" || o.json) {
		return errProfileImportUsage
	}
	return nil
}

type importResult struct {
	DryRun          bool                   `json:"dry_run"`
	Count           int                    `json:"count"`
	ProductionCount int                    `json:"production_count"`
	AssignedCount   int                    `json:"assigned_count"`
	Profiles        []config.ImportProfile `json:"profiles"`
}

func readProfileManifest(path string, in io.Reader) ([]byte, error) {
	unreadable := errors.New("use --file with a readable local JSON file or - for piped input")
	if path != "-" {
		if strings.Contains(path, "://") || strings.HasPrefix(filepath.ToSlash(path), "//") {
			return nil, unreadable
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return nil, unreadable
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, unreadable
		}
		defer f.Close()
		in = f
	} else if in == nil || isTerminal(in) {
		return nil, unreadable
	}
	raw, err := io.ReadAll(io.LimitReader(in, config.MaxImportBytes+1))
	if err != nil {
		return nil, unreadable
	}
	if len(raw) > config.MaxImportBytes {
		return nil, fmt.Errorf("manifest exceeds %d bytes", config.MaxImportBytes)
	}
	return raw, nil
}

func (p printer) importProfiles(ctx context.Context, o options, in io.Reader) int {
	fail := func(code int, err error) int { return report(p.err, p.machine, code, err) }
	raw, err := readProfileManifest(o.file, in)
	if err != nil {
		return fail(2, err)
	}
	cfg, err := config.LoadForImport()
	if err != nil {
		return fail(1, profileError(err))
	}
	next, profiles, err := cfg.PlanImport(raw)
	if err != nil {
		return fail(2, err)
	}
	if err := ctx.Err(); err != nil {
		return fail(1, err)
	}
	if o.apply {
		if err := config.Save(next); err != nil {
			return fail(1, errcode.Redact(err, "cannot save the imported profiles, check config.json directory permissions"))
		}
	}
	p.audit.Result(len(profiles), false)
	result := importResult{DryRun: o.dryRun, Count: len(profiles), Profiles: profiles}
	for _, profile := range profiles {
		if profile.Production {
			result.ProductionCount++
		}
		if profile.Client != "" {
			result.AssignedCount++
		}
	}
	if p.machine {
		err = json.NewEncoder(p.out).Encode(result)
	} else {
		action := "Imported"
		if o.dryRun {
			action = "Dry run, would import"
		}
		table := &db.QueryResult{Columns: []string{"Name", "Source", "Production", "Client"}}
		for _, profile := range profiles {
			table.Rows = append(table.Rows, []string{profile.Name, profile.Source, strconv.FormatBool(profile.Production), profile.Client})
		}
		if _, err = fmt.Fprintf(p.out, "%s %d profiles (%d production, %d assigned)\n", action, result.Count, result.ProductionCount, result.AssignedCount); err == nil {
			err = p.table(table)
		}
	}
	if err != nil {
		if o.apply {
			return fail(1, errors.New("profiles saved but could not write the receipt to stdout"))
		}
		return fail(1, errors.New("cannot write the import plan to stdout"))
	}
	return 0
}
