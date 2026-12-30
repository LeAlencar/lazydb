package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/spf13/pflag"
)

const verifyRule = "observed.ok checks the file set, sizes and SHA-256. ok also requires declared complete coverage and all requested mask positions. A mismatch returns the result and exits 1. Verification cannot establish data quality or inspect masking."

func (o options) validateManifestFlags(f *pflag.FlagSet, duplicate string) error {
	if f.Changed("require-mask") && !isReportDeliver(f) && !(f.Arg(0) == "batch" && f.Arg(1) == "deliver") {
		return errors.New("--require-mask requires report verify, report deliver or batch deliver")
	}
	if !f.Changed("manifest") {
		return nil
	}
	if f.Arg(0) != "report" || f.Arg(1) == "preview" || reportDiscovery(f) || o.suggestions.review ||
		duplicate != "" || !o.writesFiles() || o.manifestPath == "" {
		return errors.New("use --manifest NEW.json once with report or report run and file outputs")
	}
	return o.reportOptions().ValidateManifestPaths(o.outputDir)
}

// Dispatch before loading any preset, profile, credential or database.
func (o options) verifyReport(ctx context.Context, f *pflag.FlagSet, duplicate string, p printer) int {
	invalid := duplicate != "" || f.NArg() < 3 || f.Changed("format") && o.format != "json" && (o.format != "table" || o.json)
	f.Visit(func(flag *pflag.Flag) {
		switch flag.Name {
		case "format", "json", "require-mask":
		default:
			invalid = true
		}
	})
	if invalid || export.ValidateDeliverySelection(f.Arg(2), f.Args()[3:]) != nil {
		return report(p.err, p.machine, 2, errors.New("use report verify MANIFEST [NAME ...] [--require-mask INDEX]... with distinct sibling filenames and no target"))
	}
	required, err := o.requiredMaskIndexes()
	if err != nil {
		return report(p.err, p.machine, 2, err)
	}
	result, err := export.VerifyManifest(ctx, f.Arg(2), f.Args()[3:], required)
	if err != nil {
		return report(p.err, p.machine, 1, err)
	}
	p.audit.Result(len(result.Observed.Files), false)
	if p.machine {
		err = json.NewEncoder(p.out).Encode(result)
	} else {
		err = printVerification(p.out, result)
	}
	if err != nil {
		return report(p.err, p.machine, 1, errors.New("cannot write report verification result"))
	}
	if !result.OK {
		return reportFor(p.err, p.machine, 1, errors.New("report verification failed, review file integrity, declared completeness and required masks"), errcode.Verification)
	}
	return 0
}

func (o options) requiredMaskIndexes() ([]int, error) {
	var required []int
	for _, arg := range o.requiredMasks {
		n, err := strconv.Atoi(arg)
		if err != nil || n < 0 || strconv.Itoa(n) != arg || slices.Contains(required, n) {
			return nil, errors.New("supply each --require-mask as a distinct zero-based decimal index")
		}
		required = append(required, n)
	}
	return required, nil
}

func printVerification(out io.Writer, result export.Verification) error {
	var b strings.Builder
	if result.OK {
		b.WriteString("Verification passed\n")
	} else {
		b.WriteString("Verification failed\n")
	}
	integrity := "passed"
	if !result.Observed.OK {
		integrity = "failed"
	}
	fmt.Fprintf(&b, "File integrity %s · SHA-256 · %d extra entries\n", integrity, result.Observed.ExtraFiles)
	for i, file := range result.Observed.Files {
		fmt.Fprintf(&b, "  %s · %s · %s\n", render.Cell(file.Name), result.Declared.Files[i].Format, file.Status)
	}
	m := result.Declared
	fmt.Fprintf(&b, "Manifest declares %s · %s · masked columns %v (from 0)\n", db.RowCountLabel(m.RowCount), m.Completeness, m.MaskedColumns)
	if len(result.MissingMasks) != 0 {
		fmt.Fprintf(&b, "Missing required masks %v\n", result.MissingMasks)
	}
	b.WriteString("Trust the manifest separately. Byte matches cannot establish data quality or confirm masking.\n")
	_, err := io.WriteString(out, b.String())
	return err
}
