// Package fee calculates the fee Wiremit charges on a transfer.
//
// This replaces a colleague's Python function that gave wrong answers:
//
//	def calculate_fee(amount):
//	    fee = amount * 0.3
//	    if fee < 2:
//	        fee == 2
//	    return round(fee)
//
// It had four problems, each fixed below:
//
//  1. 0.3 is 30%, not 3%. The rate should be 0.03.
//  2. "fee == 2" compares fee with 2 and throws the result away. It never
//     changes fee, so the minimum fee was never applied. It should be "fee = 2".
//  3. round(fee) rounds to a whole dollar, so a fee of 7.50 became 8 (or
//     even 7, because Python's round() rounds halves to the nearest even
//     number). Fees must be rounded to cents.
//  4. It works with floating-point numbers. Floats cannot store most decimal
//     values exactly, so money calculations drift by tiny amounts. Here all
//     money is a whole number of cents (an int64), which is always exact.
package fee

const (
	// RatePercent is the fee rate: 3% of the amount.
	RatePercent = 3

	// MinimumCents is the minimum fee: USD 2.00, written as 200 cents.
	MinimumCents = 200
)

// Calculate returns the fee, in cents, for a transfer of amountCents cents.
//
// The fee is 3% of the amount, rounded to the nearest cent (halves round up),
// with a minimum of 200 cents (USD 2.00).
//
// amountCents must be positive. Checking that it is between USD 10 and
// USD 1,000 is the job of the transfer validation, not of this function.
//
// Examples: 10000 cents (USD 100.00) gives 300 cents (USD 3.00);
// 6667 cents (USD 66.67) gives 200 cents, because 3% is only USD 2.0001.
func Calculate(amountCents int64) int64 {
	// 3% of the amount is amountCents * 3 / 100. Go's integer division
	// throws away the remainder (it rounds down), so we add 50 first: any
	// remainder of half a cent or more then carries over to the next cent.
	// That is "round half up", done with integers only.
	//
	// For example, USD 108.50 is 10850 cents:
	//   10850 * 3 = 32550, and 32550 / 100 would give 325 (3.25),
	//   but (32550 + 50) / 100 = 326 (3.26), because 3% is exactly 3.255.
	fee := (amountCents*RatePercent + 50) / 100

	// Apply the minimum. Note the single "=": this assigns, unlike the
	// "==" bug in the original function.
	if fee < MinimumCents {
		fee = MinimumCents
	}

	return fee
}
