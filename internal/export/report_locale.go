package export

import (
	"errors"
	"strings"
	"time"

	"golang.org/x/text/currency"
)

// A locale belongs to one validated theme. Its column hints are read-only
// and apply to the final masked HTML table, never to the source result.
type reportLocale struct {
	language, dateFormat, numberFormat, currency string
	columns                                      map[string]string
	prefix                                       string
	scale                                        int
}

func (l *reportLocale) prepare() error {
	if l.language != "" && l.language != "en-US" && l.language != "pt-BR" {
		return errors.New("report theme language must be en-US or pt-BR")
	}
	if l.dateFormat == "" {
		l.dateFormat = "MM/DD/YYYY"
		if l.language == "pt-BR" {
			l.dateFormat = "DD/MM/YYYY"
		}
	}
	switch l.dateFormat {
	case "MM/DD/YYYY":
		l.dateFormat = "01/02/2006"
	case "DD/MM/YYYY":
		l.dateFormat = "02/01/2006"
	case "YYYY-MM-DD":
		l.dateFormat = time.DateOnly
	default:
		return errors.New("report theme date_format must be YYYY-MM-DD, MM/DD/YYYY or DD/MM/YYYY")
	}
	if l.numberFormat == "" {
		l.numberFormat = "1,234.56"
		if l.language == "pt-BR" {
			l.numberFormat = "1.234,56"
		}
	}
	if l.numberFormat != "1,234.56" && l.numberFormat != "1.234,56" {
		return errors.New("report theme number_format must be 1,234.56 or 1.234,56")
	}
	if l.currency == "" {
		for _, hint := range l.columns {
			if hint == "currency" {
				return errors.New("report theme currency columns require a currency code")
			}
		}
		return nil
	}
	unit, err := currency.ParseISO(l.currency)
	if err != nil || unit == (currency.Unit{}) || unit.String() != l.currency {
		return errors.New("report theme currency requires an uppercase ISO 4217 code")
	}
	l.scale, _ = currency.Standard.Rounding(unit)
	l.prefix = l.currency + " "
	switch l.currency {
	case "USD":
		l.prefix = "$"
		if l.language == "pt-BR" {
			l.prefix = "US$ "
		}
	case "BRL":
		l.prefix = "R$ "
	}
	return nil
}

func (l *reportLocale) display(label, value string) string {
	switch l.columns[label] {
	case "date":
		// Several drivers return SQL dates as RFC 3339 timestamps. Keep
		// the original time, precision and offset without a zone conversion.
		layout := time.DateOnly
		if len(value) > len(time.DateOnly) {
			layout = time.RFC3339Nano
		}
		if date, err := time.Parse(layout, value); err == nil {
			return date.Format(l.dateFormat) + value[len(time.DateOnly):]
		}
	case "number":
		return l.decimal(value, "", 0)
	case "currency":
		return l.decimal(value, l.prefix, l.scale)
	}
	return value
}

// Format ordinary decimal strings directly. This preserves long integers
// and fractional digits without floating-point conversion or rounding.
func (l *reportLocale) decimal(raw, prefix string, scale int) string {
	s := raw
	var sign string
	if strings.HasPrefix(s, "-") || strings.HasPrefix(s, "+") {
		sign, s = s[:1], s[1:]
	}
	whole, fraction, point := strings.Cut(s, ".")
	if whole == "" || point && fraction == "" || strings.Trim(whole, "0123456789") != "" || strings.Trim(fraction, "0123456789") != "" {
		return raw
	}
	group, decimal := byte(','), byte('.')
	if l.numberFormat == "1.234,56" {
		group, decimal = '.', ','
	}
	var b strings.Builder
	b.Grow(len(raw) + len(whole)/3 + len(prefix) + scale + 1)
	b.WriteString(sign)
	b.WriteString(prefix)
	for i := range len(whole) {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(group)
		}
		b.WriteByte(whole[i])
	}
	if point || scale > 0 {
		b.WriteByte(decimal)
		b.WriteString(fraction)
		for i := len(fraction); i < scale; i++ {
			b.WriteByte('0')
		}
	}
	return b.String()
}
