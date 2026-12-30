package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/opmeta"
	"github.com/spf13/pflag"
)

const maxOPItems = 32

var errOPUsage = errors.New("use connections op-list VAULT_ID (databases | fields ITEM_ID...) or connections import-op --file FILE (--dry-run | --apply --review-id ID)")

// Check the complete selection before starting even the first subprocess.
func (o options) validateOPList(f *pflag.FlagSet) error {
	invalid := false
	f.Visit(func(flag *pflag.Flag) {
		if flag.Name != "json" && flag.Name != "format" {
			invalid = true
		}
	})
	if invalid || !opmeta.ValidID(f.Arg(2)) ||
		f.Changed("format") && o.format != "json" && (o.format != "table" || o.json) {
		return errOPUsage
	}
	if f.Arg(3) == "databases" && f.NArg() == 4 {
		return nil
	}
	if f.Arg(3) != "fields" || f.NArg() < 5 || f.NArg() > 4+maxOPItems {
		return errOPUsage
	}
	seen := map[string]bool{}
	for _, item := range f.Args()[4:] {
		key := strings.ToLower(item)
		if !opmeta.ValidID(item) || seen[key] {
			return errOPUsage
		}
		seen[key] = true
	}
	return nil
}

type opChoice struct {
	Item  string `json:"item"`
	Field string `json:"field,omitempty"`
	Label string `json:"label"`
}

type opListResult struct {
	Choices []opChoice `json:"choices"`
}

func (p printer) listOP(ctx context.Context, args []string) int {
	fail := func(err error) int { return report(p.err, p.machine, 1, err) }
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	vault := args[0]
	result := opListResult{Choices: []opChoice{}}
	if args[1] == "databases" {
		items, err := opmeta.Databases(ctx, vault)
		if err != nil {
			return fail(err)
		}
		for _, item := range items {
			result.Choices = append(result.Choices, opChoice{Item: item.ID, Label: item.Label})
		}
	} else {
		for _, id := range args[2:] {
			fields, err := opmeta.List(ctx, vault, id)
			if err != nil {
				return fail(err)
			}
			if len(result.Choices)+len(fields) > opmeta.MaxChoices {
				return fail(opmeta.ErrTooLarge)
			}
			for _, field := range fields {
				result.Choices = append(result.Choices, opChoice{Item: id, Field: field.ID, Label: field.Label})
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	p.audit.Result(len(result.Choices), false)
	var err error
	if p.machine {
		err = json.NewEncoder(p.out).Encode(result)
	} else {
		table := &db.QueryResult{Columns: []string{"Item ID", "Label"}}
		if args[1] == "fields" {
			table.Columns = []string{"Item ID", "Field ID", "Label"}
		}
		for _, choice := range result.Choices {
			row := []string{choice.Item, choice.Label}
			if choice.Field != "" {
				row = []string{choice.Item, choice.Field, choice.Label}
			}
			table.Rows = append(table.Rows, row)
		}
		err = p.table(table)
	}
	if err != nil {
		return fail(errors.New("cannot write 1Password choices to stdout"))
	}
	return 0
}

type opImportResult struct {
	DryRun bool `json:"dry_run"`
	Count  int  `json:"count"`
	config.OPImportReview
}

func (p printer) printOPReview(dryRun bool, review config.OPImportReview) error {
	p.audit.Result(len(review.Profiles), false)
	if p.machine {
		return json.NewEncoder(p.out).Encode(opImportResult{DryRun: dryRun, Count: len(review.Profiles), OPImportReview: review})
	}
	action := "Imported"
	if dryRun {
		action = "Dry run, selected"
	}
	if _, err := fmt.Fprintf(p.out, "%s %d profiles (%d conflicts)\n", action, len(review.Profiles), review.Conflicts); err != nil {
		return err
	}
	table := &db.QueryResult{Columns: []string{"Name", "Driver", "Production", "Client"}}
	if review.ClientAction != "" {
		table.Columns = append(table.Columns, "Action", "Alias", "Masks per report")
	}
	table.Columns = append(table.Columns, "Conflict")
	for _, row := range review.Profiles {
		cells := []string{row.Name, row.Driver, strconv.FormatBool(row.Production), row.Client}
		if review.ClientAction != "" {
			counts := ""
			if len(row.MaskCounts) > 0 {
				data, err := json.Marshal(row.MaskCounts)
				if err != nil {
					return err
				}
				counts = string(data)
			}
			cells = append(cells, review.ClientAction, row.Alias, counts)
		}
		table.Rows = append(table.Rows, append(cells, row.Conflict))
	}
	if err := p.table(table); err != nil || !dryRun {
		return err
	}
	if review.Conflicts != 0 {
		_, err := fmt.Fprintln(p.out, "Resolve conflicts and repeat --dry-run before applying.")
		return err
	}
	_, err := fmt.Fprintf(p.out, "To save the reviewed selection, use --apply --review-id %s\n", review.ReviewID)
	return err
}
