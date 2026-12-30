package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/BurntSushi/toml"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/rowdata"
	"github.com/spf13/pflag"
)

const maxWorkbookPlan = 1 << 20

func workbookGuide() any {
	return map[string]any{
		"offline":    true,
		"source":     "--file PLAN is a reviewed TOML file. Each [[sheets]] entry needs a unique name and a file below the plan directory. Order is preserved.",
		"example":    "[[sheets]]\nname = \"Sales\"\nfile = \"sales.json\"\ntypes = { total = \"number\" }\nmask = [\"email\"]",
		"input":      "Set input per sheet to json (default), jsonl or csv. The render input limits apply per file.",
		"types":      "Match exact, unique labels. Default text. Use number (up to 15 significant digits), date (YYYY-MM-DD) or boolean (true, false, 1, 0).",
		"mask":       "Every --mask entry must match every sheet. The optional sheet mask array adds local entries. Masks override conversions.",
		"max_bytes":  maxWorkbookPlan,
		"max_sheets": export.MaxSheets,
		"outputs":    []string{"--xlsx"},
		"result":     []string{"row_count", "truncated", "files", "sheets"},
	}
}

func (o options) validateWorkbook(f *pflag.FlagSet) error {
	var extra bool
	f.Visit(func(flag *pflag.Flag) {
		switch flag.Name {
		case "file", "xlsx", "mask", "format", "json":
		default:
			extra = true
		}
	})
	if extra || f.NArg() != 1 || o.file == "" || o.file == "-" || o.xlsxPath == "" || o.xlsxPath == "-" ||
		o.format != "" && o.format != "table" && o.format != "json" {
		return errors.New("usage: lazydb workbook -f PLAN.toml --xlsx NEW.xlsx [--mask COLUMN] [--json | --format table]")
	}
	return nil
}

func (p printer) workbook(ctx context.Context, o options) int {
	fail := func(code int, err error) int { return report(p.err, p.machine, code, err) }
	root, err := os.OpenRoot(filepath.Dir(o.file))
	if err != nil {
		return fail(1, errors.New("cannot open workbook plan directory"))
	}
	defer root.Close()
	plan, err := openWorkbookFile(root, filepath.Base(o.file))
	if err != nil {
		return fail(1, errors.New("cannot open workbook plan"))
	}
	defer plan.Close()
	raw, err := io.ReadAll(io.LimitReader(plan, maxWorkbookPlan+1))
	if err != nil {
		return fail(1, errors.New("cannot read workbook plan"))
	}
	sheets, err := parseWorkbookPlan(raw, root, o.maskArgs)
	if err != nil {
		return fail(2, err)
	}
	result, err := export.Workbook(ctx, o.xlsxPath, sheets)
	if err != nil {
		return p.exportError(1, err)
	}
	if p.machine {
		p.audit.Result(result.Summary.RowCount, result.Summary.Truncated)
		if err := json.NewEncoder(p.out).Encode(result); err != nil {
			return p.exportError(1, err)
		}
		return 0
	}
	for _, sheet := range result.Sheets {
		status := ""
		if sheet.Truncated {
			status = " · truncated"
		}
		if _, err := fmt.Fprintf(p.out, "%s · %s%s\n", render.Cell(sheet.Name), db.RowCountLabel(sheet.RowCount), status); err != nil {
			return fail(1, err)
		}
	}
	if err := p.receipt(result.Summary, "truncated"); err != nil {
		return fail(1, err)
	}
	return 0
}

type workbookInput struct {
	Name  string            `toml:"name"`
	File  string            `toml:"file"`
	Input string            `toml:"input"`
	Types map[string]string `toml:"types"`
	Mask  []string          `toml:"mask"`
}

func parseWorkbookPlan(raw []byte, root *os.Root, globalMask []string) ([]export.Sheet, error) {
	if len(raw) > maxWorkbookPlan {
		return nil, errors.New("workbook plan exceeds 1 MiB")
	}
	var plan struct {
		Sheets []workbookInput `toml:"sheets"`
	}
	meta, err := toml.Decode(string(raw), &plan)
	if err != nil || len(meta.Undecoded()) != 0 {
		return nil, errors.New("invalid workbook TOML, use [[sheets]] with name, file and optional input, types and mask")
	}
	// TOML struct matching also accepts case variants. Reject them so two
	// spellings cannot silently replace a reviewed mask or input path.
	for _, key := range meta.Keys() {
		if key[0] != "sheets" || len(key) > 1 && !slices.Contains([]string{"name", "file", "input", "types", "mask"}, key[1]) {
			return nil, errors.New("use lowercase workbook fields")
		}
	}
	if len(plan.Sheets) == 0 || len(plan.Sheets) > export.MaxSheets {
		return nil, fmt.Errorf("workbook requires 1 to %d [[sheets]] entries", export.MaxSheets)
	}
	sheets := make([]export.Sheet, len(plan.Sheets))
	for i, src := range plan.Sheets {
		if !filepath.IsLocal(src.File) || src.File == "-" {
			return nil, fmt.Errorf("sheet %d: expected a local file relative to the plan directory", i+1)
		}
		if src.Input == "" {
			src.Input = "json"
		}
		if src.Input != "json" && src.Input != "jsonl" && src.Input != "csv" {
			return nil, fmt.Errorf("sheet %d: expected input json, jsonl or csv", i+1)
		}
		mask, err := export.ParseMask(slices.Concat(globalMask, src.Mask))
		if err != nil {
			return nil, fmt.Errorf("sheet %d: %w", i+1, err)
		}
		sheets[i] = export.Sheet{
			Name: src.Name, Types: src.Types, Mask: mask,
			Read: func(ctx context.Context) (*db.QueryResult, error) {
				f, err := openWorkbookFile(root, src.File)
				if err != nil {
					return nil, err
				}
				defer f.Close()
				return rowdata.Read(ctx, f, src.Input)
			},
		}
	}
	return sheets, nil
}

func openWorkbookFile(root *os.Root, path string) (*os.File, error) {
	info, err := root.Stat(path)
	if err == nil && info.Mode().IsRegular() {
		if f, err := root.Open(path); err == nil {
			return f, nil
		}
	}
	return nil, errors.New("cannot open regular input file within the workbook plan directory")
}
