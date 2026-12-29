package contract

import (
	"cmp"
	"math/big"
	"strings"
)

// A nonzero decimal is sign * 0.digits * 10^order. Keep the order separate
// so even an exponent with thousands of digits never expands into zeros.
type decimal struct {
	sign   int
	digits string
	order  *big.Int
}

// The caller has checked the number grammar and the operand size.
func parseDecimal(s string) *decimal {
	sign := 1
	if s[0] == '-' {
		sign = -1
	}
	s = strings.TrimLeft(s, "+-")
	mantissa, exponent, _ := strings.Cut(strings.Replace(s, "E", "e", 1), "e")
	whole, fraction, _ := strings.Cut(mantissa, ".")
	digits := strings.TrimLeft(whole+fraction, "0")
	if digits == "" {
		return &decimal{}
	}
	order := big.NewInt(int64(len(digits) - len(fraction)))
	if exponent != "" {
		e, _ := new(big.Int).SetString(exponent, 10)
		order.Add(order, e)
	}
	return &decimal{sign: sign, digits: strings.TrimRight(digits, "0"), order: order}
}

func (d *decimal) compare(other *decimal) int {
	if d.sign != other.sign || d.sign == 0 {
		return cmp.Compare(d.sign, other.sign)
	}
	if n := d.order.Cmp(other.order); n != 0 {
		return d.sign * n
	}
	// With trailing zeros removed a longer prefix match is always larger
	// in magnitude, just as if we had padded the shorter one with zeros.
	return d.sign * strings.Compare(d.digits, other.digits)
}

func (d *decimal) key() string {
	if d.sign == 0 {
		return "0"
	}
	sign := ""
	if d.sign < 0 {
		sign = "-"
	}
	return sign + d.digits + "e" + d.order.String()
}
