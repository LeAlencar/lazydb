package export

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type cellKind uint8

const (
	cellText cellKind = iota
	cellNumber
	cellDate
	cellBoolean
	cellMasked
)

// A type must select exactly one label. Masks intentionally cover every
// occurrence and override conversion, including for invalid private values.
func (s Sheet) columnTypes(columns []string) ([]cellKind, error) {
	hide, err := s.Mask.columns(columns)
	if err != nil {
		return nil, err
	}
	kinds := make([]cellKind, len(columns))
	found := make(map[string]bool)
	for i, label := range columns {
		if typ, ok := s.Types[label]; ok {
			if found[label] {
				return nil, fmt.Errorf("type selector matches duplicate columns at column %d", i+1)
			}
			found[label] = true
			switch typ {
			case "text":
			case "number":
				kinds[i] = cellNumber
			case "date":
				kinds[i] = cellDate
			case "boolean":
				kinds[i] = cellBoolean
			default:
				return nil, fmt.Errorf("column %d: expected type text, number, date or boolean", i+1)
			}
		}
		if hide[i] {
			kinds[i] = cellMasked
		}
	}
	if len(found) != len(s.Types) {
		return nil, errors.New("type selector did not match an exact column label")
	}
	return kinds, nil
}

func (b *workbook) writeTyped(kind cellKind, value string) error {
	switch kind {
	case cellNumber:
		if !excelNumber(value) {
			return errors.New("expected a decimal in Excel's numeric range with at most 15 significant digits")
		}
		b.sheet.WriteString(` t="n"><v>` + value + `</v></c>`)
	case cellDate:
		date, err := time.Parse(time.DateOnly, value)
		if err != nil || date.Year() < 1900 {
			return errors.New("expected YYYY-MM-DD from 1900-01-01 through 9999-12-31")
		}
		// Excel counts from 1899-12-31 and reserves serial 60 for a fictitious
		// leap day. Unix seconds avoid time.Duration overflow for distant dates.
		serial := (date.Unix() - excelEpoch) / 86400
		if serial >= 60 {
			serial++
		}
		b.dates = true
		b.sheet.WriteString(` s="4" t="n"><v>` + strconv.FormatInt(serial, 10) + `</v></c>`)
	case cellBoolean:
		switch {
		case value == "1" || strings.EqualFold(value, "true"):
			b.sheet.WriteString(` t="b"><v>1</v></c>`)
		case value == "0" || strings.EqualFold(value, "false"):
			b.sheet.WriteString(` t="b"><v>0</v></c>`)
		default:
			return errors.New("expected true, false, 1 or 0")
		}
	default:
		return errors.New("invalid XLSX cell type")
	}
	return nil
}

var (
	excelEpoch  = time.Date(1899, 12, 31, 0, 0, 0, 0, time.UTC).Unix()
	decimalCell = regexp.MustCompile(`^[+-]?[0-9]+(\.[0-9]+)?([Ee][+-]?[0-9]+)?$`)
)

// Validate the original decimal before conversion can round excess digits.
// Use float64 only to check Excel's range, never to rewrite the input.
func excelNumber(value string) bool {
	if len(value) > 32767 || !decimalCell.MatchString(value) {
		return false
	}
	mantissa := value
	if i := strings.IndexAny(value, "eE"); i >= 0 {
		mantissa = value[:i]
	}
	digits := strings.Trim(strings.Replace(mantissa, ".", "", 1), "+-0")
	if len(digits) > 15 {
		return false
	}
	n, err := strconv.ParseFloat(value, 64)
	return err == nil && (digits == "" || math.Abs(n) >= 2.2251e-308 && math.Abs(n) <= 9.99999999999999e307)
}
