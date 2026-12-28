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

const contractRule = "--contract FILE checks exact ordered labels and masked values after row limits. Use version 1 JSON with columns (label, types, nullable) and optional inclusive min_rows and max_rows. Excludes --paged and --suggest-masks. Check truncation separately."

func contractGuide() any {
	return map[string]any{
		"commands": []string{"report", "report run", "report deliver", "render"},
		"usage":    contractRule, "max_bytes": contract.MaxBytes,
		"example": map[string]any{
			"version": 1, "min_rows": 1,
			"columns": []any{map[string]any{"label": "id", "types": []string{"integer"}, "nullable": false}},
		},
		"types":   contract.Types(),
		"failure": "error.contract includes rule and one-based column ordinal (row ordinal for count bounds). Cell failures also include row.",
	}
}

func (b *schemaBuilder) contractViolation() *schema {
	s := b.of(contract.Violation{})
	if b.err == nil {
		s.Properties["rule"].Enum = []any{"column_count", "label", "type", "nullable", "min_rows", "max_rows"}
		s.Properties["ordinal"].Minimum = new(1.0)
		s.Properties["row"].Minimum = new(1.0)
	}
	return s
}
