package cli

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/spf13/pflag"
)

// In the order used by the report receipt, independent of flag order.
var reportFormats = []string{"csv", "pdf", "html", "xlsx", "parquet"}

func validReportFormats(formats []string) bool {
	for i, format := range formats {
		if !slices.Contains(reportFormats, format) || slices.Contains(formats[:i], format) {
			return false
		}
	}
	return len(formats) > 0
}

func (o options) validateReportDirectory(f *pflag.FlagSet) error {
	if !(f.Arg(0) == "report" && f.Arg(1) == "run" || f.Arg(0) == "batch" && (f.Arg(1) == "report" || f.Arg(1) == "deliver")) {
		return errors.New("--output-dir and --output-format require report run, batch report or batch deliver")
	}
	if o.outputDir == "" || o.outputDir == "-" || !utf8.ValidString(o.outputDir) || strings.ContainsRune(o.outputDir, 0) {
		return errors.New("choose an existing directory with --output-dir")
	}
	if slices.ContainsFunc(reportFormats, f.Changed) {
		return errors.New("cannot combine --output-dir with explicit report file paths")
	}
	if len(o.outputFormats) == 0 {
		return errors.New("--output-dir requires at least one --output-format")
	}
	if !validReportFormats(o.outputFormats) {
		return errors.New("choose each --output-format once from " + strings.Join(reportFormats, ", "))
	}
	if f.Changed("title") && !slices.Contains(o.outputFormats, "html") && !slices.Contains(o.outputFormats, "pdf") {
		return errors.New("--title requires --output-format html or pdf")
	}
	return nil
}

// Only the validated template name and a fresh random suffix enter the
// filename. The exporter still reserves the entire set with exclusive opens.
func (o *options) setReportPaths(name string) error {
	dir := o.outputDir
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return errors.New("--output-dir must name an existing directory")
	}
	o.setReportNames(directoryPrefix(dir), name)
	return nil
}

// Keep the path as supplied. Cleaning link/.. can change its destination.
func directoryPrefix(dir string) string {
	if dir == filepath.VolumeName(dir) && !filepath.IsAbs(dir) {
		dir += "." // A bare Windows drive refers to its current directory.
	}
	if !os.IsPathSeparator(dir[len(dir)-1]) {
		dir += string(os.PathSeparator)
	}
	return dir
}

func (o *options) setReportNames(prefix, name string) {
	base := prefix + name + "-" + rand.Text()
	for _, format := range o.outputFormats {
		path := base + "." + format
		switch format {
		case "csv":
			o.csvPath = path
		case "pdf":
			o.pdfPath = path
		case "html":
			o.htmlPath = path
		case "parquet":
			o.parquetPath = path
		case "xlsx":
			o.xlsxPath = path
		}
	}
}
