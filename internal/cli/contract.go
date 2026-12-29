package cli

import (
	"errors"
	"strings"

	"github.com/lealencar/lazydb/internal/contract"
	"github.com/spf13/pflag"
)

// Fail closed if another flag consumed --contract as its value. A literal
// argument after the positional separator is still input, never an option.
func (o options) validateContract(f *pflag.FlagSet, args []string, duplicate string, parseFailed bool) error {
	if at := f.ArgsLenAtDash(); at >= 0 {
		args = args[:len(args)-(f.NArg()-at)]
	}
	requested := 0
	for _, arg := range args {
		if name, _, _ := strings.Cut(arg, "="); name == "--contract" {
			requested++
		}
	}
	if requested == 0 && !f.Changed("contract") {
		return nil
	}
	supported := f.Arg(0) == "render" || f.Arg(0) == "report" && !reportDiscovery(f) && f.Arg(1) != "preview"
	if !supported || o.paged || o.suggestions.review || parseFailed || requested != 1 || duplicate != "" ||
		o.contractPath == "" || o.contractPath == "-" || strings.HasPrefix(o.contractPath, "--") {
		return errors.New("use --contract FILE once on report, report run, report deliver or render without --paged or --suggest-masks")
	}
	return nil
}

const contractRule = "--contract FILE checks exact ordered labels and masked values after row limits. JSON versions 1 and 2 require columns (label, types, nullable) and allow inclusive min_rows and max_rows. Version 2 adds allowed strings, inclusive numeric min and max, comparisons and unique keys using one-based column positions. Nullable NULLs skip these rules. Excludes --paged and --suggest-masks. Check truncation separately."

func contractGuide() any {
	return map[string]any{
		"commands": []string{"report", "report run", "report deliver", "render"},
		"usage":    contractRule, "max_bytes": contract.MaxBytes,
		"example": map[string]any{
			"version": 1, "min_rows": 1,
			"columns": []any{map[string]any{"label": "id", "types": []string{"integer"}, "nullable": false}},
		},
		"version_2": map[string]any{
			"operands":         "Use a single non-binary type or numeric types. Compare like types. Numbers compare exactly, other values by UTF-8 bytes.",
			"operators":        contract.Operators(),
			"max_number_bytes": contract.MaxNumberBytes,
			"max_unique_keys":  contract.MaxUniqueKeys,
			"max_unique_bytes": contract.MaxUniqueBytes,
			"example": map[string]any{
				"version": 2,
				"columns": []any{
					map[string]any{"label": "id", "types": []string{"integer"}, "nullable": false},
					map[string]any{"label": "status", "types": []string{"text"}, "nullable": false, "allowed": []string{"open", "paid"}},
					map[string]any{"label": "paid", "types": []string{"number"}, "nullable": false, "min": "0"},
					map[string]any{"label": "total", "types": []string{"number"}, "nullable": false, "max": "1000"},
				},
				"comparisons": []any{map[string]any{"left": 3, "op": "<=", "right": 4}},
				"unique":      [][]int{{1, 2}},
			},
		},
		"types":   contract.Types(),
		"failure": "error.contract includes rule and one-based column ordinal (row ordinal for count bounds). Cell failures include row. For comparisons use the left column, for unique keys the first component.",
	}
}

func (b *schemaBuilder) contractViolation() *schema {
	s := b.of(contract.Violation{})
	if b.err == nil {
		s.Properties["rule"].Enum = []any{"column_count", "label", "type", "nullable", "min_rows", "max_rows",
			"allowed", "range", "comparison", "unique", "unique_limit", "number_limit"}
		s.Properties["ordinal"].Minimum = new(1.0)
		s.Properties["row"].Minimum = new(1.0)
	}
	return s
}
