package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/spf13/pflag"
)

func (o options) validateFocus(f *pflag.FlagSet) error {
	if !f.Changed("budget") && !f.Changed("annotations") && o.format != "markdown" {
		return nil
	}
	if f.Arg(0) != "context" || o.table == "" || o.budget < 1 || o.format == "table" {
		return errors.New("use context --table NAME --budget N with a positive budget and JSON or Markdown output")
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
	r, err := catalog.Focus(ctx, pool, schema, o.table, o.depth, o.limit, opts)
	if errors.Is(err, catalog.ErrBudget) {
		return errcode.InvalidInput.Wrap(err)
	}
	if err != nil {
		return err
	}
	p.audit.Result(len(r.Tables), r.Truncated)
	if p.machine {
		return json.NewEncoder(p.out).Encode(r)
	}
	_, err = io.WriteString(p.out, r.Markdown())
	return err
}
