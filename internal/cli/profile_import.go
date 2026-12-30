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
	fromOP := f.Arg(1) == "import-op"
	if (fromOP && o.apply) != f.Changed("review-id") || f.Changed("review-id") && len(o.reviewID) != 64 {
		return errOPUsage
	}
	invalid := false
	f.Visit(func(flag *pflag.Flag) {
		switch flag.Name {
		case "file", "dry-run", "apply", "json", "format", "review-id":
		default:
			invalid = true
		}
	})
	if invalid || f.NArg() != 2 || strings.TrimSpace(o.file) == "" || o.file != "-" && strings.HasPrefix(o.file, "-") ||
		f.Changed("dry-run") == f.Changed("apply") || !o.dryRun && !o.apply ||
		f.Changed("format") && o.format != "json" && (o.format != "table" || o.json) {
		if fromOP {
			return errOPUsage
		}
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

func (p printer) importProfiles(ctx context.Context, o options, in io.Reader, fromOP bool) int {
	fail := func(code int, err error) int { return report(p.err, p.machine, code, err) }
	raw, err := readProfileManifest(o.file, in)
	if err != nil {
		return fail(2, err)
	}
	cfg, err := config.LoadForImport()
	if err != nil {
		return fail(1, profileError(err))
	}
	var next *config.Config
	var profiles []config.ImportProfile
	var review config.OPImportReview
	if fromOP {
		next, review, err = cfg.PlanOPImport(raw)
		if err == nil && review.BindConfigRevision() != nil {
			return fail(1, errors.New("cannot check config.json revision, repeat --dry-run"))
		}
		if err == nil && o.apply && (next == nil || o.reviewID != review.ReviewID) {
			return fail(2, errors.New("selection changed, conflicts found or review ID mismatch, repeat --dry-run and review the plan"))
		}
	} else {
		next, profiles, err = cfg.PlanImport(raw)
	}
	if err != nil {
		return fail(2, err)
	}
	if err := ctx.Err(); err != nil {
		return fail(1, err)
	}
	if o.apply {
		if review.ClientAction != "" {
			err = cfg.SaveOPImport(ctx, next)
			if err != nil {
				return fail(1, errcode.Redact(err, "cannot save client and profiles, check for config.json changes or permission errors and repeat --dry-run"))
			}
		} else if err := config.Save(next); err != nil {
			return fail(1, errcode.Redact(err, "cannot save the imported profiles, check config.json directory permissions"))
		}
	}
	if fromOP {
		err = p.printOPReview(o.dryRun, review)
	} else {
		err = p.printImport(o.dryRun, profiles)
	}
	if err != nil {
		if o.apply {
			return fail(1, errors.New("profiles saved but could not write the receipt to stdout"))
		}
		return fail(1, errors.New("cannot write the import plan to stdout"))
	}
	return 0
}

func (p printer) printImport(dryRun bool, profiles []config.ImportProfile) error {
	p.audit.Result(len(profiles), false)
	result := importResult{DryRun: dryRun, Count: len(profiles), Profiles: profiles}
	for _, profile := range profiles {
		if profile.Production {
			result.ProductionCount++
		}
		if profile.Client != "" {
			result.AssignedCount++
		}
	}
	if p.machine {
		return json.NewEncoder(p.out).Encode(result)
	}
	action := "Imported"
	if dryRun {
		action = "Dry run, would import"
	}
	table := &db.QueryResult{Columns: []string{"Name", "Source", "Production", "Client"}}
	for _, profile := range profiles {
		table.Rows = append(table.Rows, []string{profile.Name, profile.Source, strconv.FormatBool(profile.Production), profile.Client})
	}
	if _, err := fmt.Fprintf(p.out, "%s %d profiles (%d production, %d assigned)\n", action, result.Count, result.ProductionCount, result.AssignedCount); err != nil {
		return err
	}
	return p.table(table)
}
