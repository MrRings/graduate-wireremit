package money

import (
	"encoding/json"
	"testing"
)

func TestParse(t *testing.T) {
	valid := []struct {
		in   string
		want Cents
	}{
		{"10", 1000},
		{"10.0", 1000},
		{"10.5", 1050},
		{"66.67", 6667},
		{"0.29", 29}, // 0.29 * 100 is 28.999999999999996 as a float
		{"1000.00", 100000},
		{"007.10", 710},
	}
	for _, tc := range valid {
		got, err := Parse(tc.in)
		if err != nil {
			t.Errorf("Parse(%q) returned error %v, want %d", tc.in, err, tc.want)
			continue
		}
		if got != tc.want {
			t.Errorf("Parse(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}

	invalid := []string{
		"",                 // empty
		"-10",              // negative
		"10.005",           // a fraction of a cent
		"1e3",              // exponent
		"10.",              // no digits after the point
		".50",              // no digits before the point
		"1,000",            // thousands separator
		"ten",              // not a number
		"12.3.4",           // two points
		"9999999999999999", // too long, would overflow
	}
	for _, in := range invalid {
		if got, err := Parse(in); err == nil {
			t.Errorf("Parse(%q) = %d, want an error", in, got)
		}
	}
}

func TestString(t *testing.T) {
	tests := []struct {
		in   Cents
		want string
	}{
		{0, "0.00"},
		{5, "0.05"},
		{200, "2.00"},
		{6667, "66.67"},
		{25750, "257.50"},
		{-150, "-1.50"},
	}
	for _, tc := range tests {
		if got := tc.in.String(); got != tc.want {
			t.Errorf("Cents(%d).String() = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestMarshalJSON(t *testing.T) {
	b, err := json.Marshal(struct {
		Total Cents `json:"total"`
	}{Total: 25750})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(b), `{"total":257.50}`; got != want {
		t.Errorf("json.Marshal = %s, want %s", got, want)
	}
}
