package fee

import "testing"

// TestCalculate is a table-driven test, the usual style in Go: each row of
// the table is one case, and a single loop checks them all. Adding a case is
// one more line.
//
// Run with: go test ./internal/fee -v
func TestCalculate(t *testing.T) {
	tests := []struct {
		name        string
		amountCents int64
		wantCents   int64
	}{
		// The five cases from the brief.
		{"brief: 10.00 pays the minimum", 1000, 200},
		{"brief: 50.00 pays the minimum", 5000, 200},
		{"brief: 66.67 pays the minimum (3% is 2.0001)", 6667, 200},
		{"brief: 100.00 pays 3%", 10000, 300},
		{"brief: 1000.00 pays 3%", 100000, 3000},

		// Around the minimum: 3% of 66.67 is 2.0001, which rounds to 2.00.
		// From 66.84 upwards, 3% rounds to more than 2.00.
		{"66.83: 3% is 2.0049, rounds down to the minimum", 6683, 200},
		{"66.84: 3% is 2.0052, rounds up past the minimum", 6684, 201},

		// Rounding to the nearest cent, halves round up.
		{"108.49: 3% is 3.2547, rounds down", 10849, 325},
		{"108.50: 3% is exactly 3.255, half rounds up", 10850, 326},
		{"250.00: 3% is 7.50, kept in cents, not rounded to a dollar", 25000, 750},
		{"75.00: 3% is 2.25", 7500, 225},

		// The largest allowed amount, plus one cent below it.
		{"999.99: 3% is 29.9997, rounds to 30.00", 99999, 3000},
	}

	for _, tc := range tests {
		// t.Run gives each case its own name in the output, so a failure
		// says exactly which case broke.
		t.Run(tc.name, func(t *testing.T) {
			got := Calculate(tc.amountCents)
			if got != tc.wantCents {
				t.Errorf("Calculate(%d) = %d cents, want %d cents", tc.amountCents, got, tc.wantCents)
			}
		})
	}
}
