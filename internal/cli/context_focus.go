package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/spf13/pflag"
)

func (o options) validateBudget(f *pflag.FlagSet) error {
	if f.Arg(0) == "query" && f.Changed("budget") {
		if o.budget < 1 || o.format != "" && o.format != "json" || f.Changed("page") || f.Changed("page-token") || f.Changed("annotations") || f.Changed("glossary") {
			return errors.New("use query with a positive --budget and JSON output, without paging or context options")
		}
		return nil
	}
	if f.Changed("glossary") && (f.Arg(0) != "context" || !catalog.ValidGlossaryTerm(o.glossary) || o.annotationsPath == "" || o.budget < 1) {
		return fmt.Errorf("use context --glossary TERM --annotations FILE --budget N with a nonblank term of up to %d characters and a positive budget", catalog.MaxGlossaryTerm)
	}
	if !f.Changed("budget") && !f.Changed("annotations") && o.format != "markdown" {
		return nil
	}
	if f.Arg(0) != "context" || o.table == "" && o.glossary == "" || o.budget < 1 || o.format == "table" {
		return errors.New("use context --table NAME or --glossary TERM with a positive --budget and JSON or Markdown output")
	}
	if f.Changed("annotations") && (o.annotationsPath == "" || o.annotationsPath == "-") {
		return errors.New("use --annotations FILE with a local JSON file")
	}
	return nil
}

func loadAnnotations(path string) (catalog.Annotations, error) {
	const maxSize = 1 << 20
	invalid := errcode.InvalidInput.New("expected --annotations FILE with a JSON array of unique catalog annotations up to 1 MiB")
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxSize {
		return nil, invalid
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, invalid
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if err != nil || len(data) > maxSize || !utf8.Valid(data) {
		return nil, invalid
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	var entries []catalog.Annotation
	if d.Decode(&entries) != nil || entries == nil || d.Decode(new(any)) != io.EOF {
		return nil, invalid
	}
	index, err := catalog.IndexAnnotations(entries)
	if err != nil {
		return nil, invalid
	}
	return index, nil
}

func (p printer) focus(ctx context.Context, pool db.Backend, args []string, o options) error {
	var schema string
	if len(args) > 0 {
		schema = args[0]
	}
	opts := catalog.FocusOptions{Budget: o.budget, Markdown: !p.machine, Annotations: o.annotations}
	if o.glossary != "" {
		r, err := catalog.SearchGlossary(ctx, pool, schema, o.table, o.depth, o.limit, o.glossary, opts)
		if errors.Is(err, catalog.ErrGlossaryBudget) {
			return errcode.InvalidInput.Wrap(err)
		}
		if err != nil {
			return errcode.Redact(err, "cannot inspect visible catalog for glossary search")
		}
		p.audit.Result(len(r.Matches), r.Truncated)
		return p.compactContext(r)
	}
	r, err := catalog.Focus(ctx, pool, schema, o.table, o.depth, o.limit, opts)
	if errors.Is(err, catalog.ErrBudget) {
		return errcode.InvalidInput.Wrap(err)
	}
	if err != nil {
		return err
	}
	p.audit.Result(len(r.Tables), r.Truncated)
	return p.compactContext(r)
}

func (p printer) compactContext(r interface{ Markdown() string }) error {
	if p.machine {
		return json.NewEncoder(p.out).Encode(r)
	}
	_, err := io.WriteString(p.out, r.Markdown())
	return err
}
