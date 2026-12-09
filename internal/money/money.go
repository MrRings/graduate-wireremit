// Package money converts amounts between the decimal text used in JSON
// (like 66.67) and whole cents (like 6667), without using floating-point
// numbers at any point.
//
// Why not just decode JSON numbers into a float64 and multiply by 100?
// Because 0.29 * 100 in floating point is 28.999999999999996, which would
// become 28 cents. Reading the digits as text and building the cents with
// integers is always exact.
package money

import (
	"errors"
	"strconv"
	"strings"
)

// Cents is an amount of money in US cents. USD 66.67 is Cents(6667).
//
// Making it its own type, instead of a bare int64, lets the compiler stop us
// from mixing up an amount with something else, like an id. It also lets us
// control how it is written in JSON (see MarshalJSON below).
type Cents int64

// ErrInvalidAmount is returned by Parse for text that is not a plain,
// non-negative decimal with at most two decimal places.
var ErrInvalidAmount = errors.New("amount must be a number with at most 2 decimal places, like 150 or 150.25")

// Parse turns decimal text such as "150", "150.5" or "150.25" into cents.
//
// It accepts only digits with an optional decimal point and at most two
// decimal places. It rejects negative numbers, exponents ("1e3"),
// more than two decimal places ("10.005", because there is no half cent)
// and anything else.
func Parse(s string) (Cents, error) {
	// Split "150.25" into whole = "150" and frac = "25".
	// For "150", found is false and frac is "".
	whole, frac, found := strings.Cut(s, ".")

	if whole == "" || !allDigits(whole) {
		return 0, ErrInvalidAmount
	}
	if found && (frac == "" || len(frac) > 2 || !allDigits(frac)) {
		return 0, ErrInvalidAmount
	}

	// Pad the fraction to exactly two digits: "" -> "00", "5" -> "50".
	frac = (frac + "00")[:2]

	// Very long numbers would overflow int64. Anything this long is far
	// outside the allowed range anyway, so reject it here.
	if len(whole) > 15 {
		return 0, ErrInvalidAmount
	}

	// "150" + "25" -> "15025" -> 15025 cents.
	n, err := strconv.ParseInt(whole+frac, 10, 64)
	if err != nil {
		return 0, ErrInvalidAmount
	}
	return Cents(n), nil
}

// String formats cents as a decimal with two places: Cents(6667) -> "66.67".
func (c Cents) String() string {
	sign := ""
	n := int64(c)
	if n < 0 {
		sign = "-"
		n = -n
	}
	// n / 100 is the whole dollars; n % 100 is the remaining cents.
	// twoDigits pads the cents to two digits, so 5 cents prints as "05".
	return sign + strconv.FormatInt(n/100, 10) + "." + twoDigits(n%100)
}

// MarshalJSON writes the amount as a JSON number with exactly two decimal
// places, for example 257.50. encoding/json calls this automatically for any
// Cents value it encodes.
func (c Cents) MarshalJSON() ([]byte, error) {
	return []byte(c.String()), nil
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func twoDigits(n int64) string {
	if n < 10 {
		return "0" + strconv.FormatInt(n, 10)
	}
	return strconv.FormatInt(n, 10)
}
