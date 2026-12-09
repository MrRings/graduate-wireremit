// Package store reads and writes transfers in PostgreSQL.
//
// All SQL lives here, so the HTTP code in package api never sees a query and
// this package never sees an HTTP request. Each side can change without
// touching the other.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MrRings/graduate-wireremit/internal/money"
)

// Status is the state of a transfer. The database only allows these four
// values (see the CHECK constraint in db/schema.sql).
type Status string

const (
	StatusPending   Status = "PENDING"
	StatusPaid      Status = "PAID"
	StatusFailed    Status = "FAILED"
	StatusCancelled Status = "CANCELLED"
)

// Valid reports whether s is one of the four known statuses.
func (s Status) Valid() bool {
	switch s {
	case StatusPending, StatusPaid, StatusFailed, StatusCancelled:
		return true
	}
	return false
}

// Transfer is one row of the transfers table. The `json:"..."` tags give the
// field names used in API responses.
type Transfer struct {
	ID          int64       `json:"id"`
	CustomerID  int64       `json:"customerId"`
	RecipientID int64       `json:"recipientId"`
	Amount      money.Cents `json:"amount"`
	Fee         money.Cents `json:"fee"`
	Total       money.Cents `json:"total"`
	Currency    string      `json:"currency"`
	Status      Status      `json:"status"`
	CreatedAt   time.Time   `json:"createdAt"`
	UpdatedAt   time.Time   `json:"updatedAt"`
}

// Errors the API turns into HTTP status codes. Callers compare with
// errors.Is(err, store.ErrTransferNotFound) and so on.
var (
	ErrCustomerNotFound  = errors.New("customer not found")
	ErrRecipientNotFound = errors.New("recipient not found for this customer")
	ErrTransferNotFound  = errors.New("transfer not found")
)

// NotPendingError is returned when a transfer cannot be cancelled because it
// is no longer PENDING. It carries the current status, so the API can say
// why in its error message.
type NotPendingError struct {
	Status Status
}

func (e *NotPendingError) Error() string {
	return fmt.Sprintf("transfer is %s, only PENDING transfers can be cancelled", e.Status)
}

// Store wraps a pool of database connections. A pool keeps several
// connections open and hands one to each query, so concurrent HTTP requests
// do not wait for each other or reconnect every time.
type Store struct {
	pool *pgxpool.Pool
}

// New returns a Store that uses the given connection pool.
func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// Ping checks that the database can be reached. Used by GET /health.
func (s *Store) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

// transferColumns is the column list every query below selects, in the order
// scanTransfer reads them. Money columns are converted to whole cents in SQL
// ((amount * 100)::bigint), so Go never handles a decimal or a float.
const transferColumns = `
	id, customer_id, recipient_id,
	(amount * 100)::bigint, (fee * 100)::bigint, (total * 100)::bigint,
	status, created_at, updated_at`

// scanTransfer copies one result row into a Transfer. pgx.Row is satisfied by
// both a single-row result (QueryRow) and each row of a multi-row result.
func scanTransfer(row pgx.Row) (Transfer, error) {
	var t Transfer
	err := row.Scan(
		&t.ID, &t.CustomerID, &t.RecipientID,
		&t.Amount, &t.Fee, &t.Total,
		&t.Status, &t.CreatedAt, &t.UpdatedAt,
	)
	t.Currency = "USD"
	return t, err
}

// NewTransfer holds what is needed to create a transfer. The API has already
// validated the amount and calculated the fee and total.
type NewTransfer struct {
	CustomerID  int64
	RecipientID int64
	Amount      money.Cents
	Fee         money.Cents
	Total       money.Cents
}

// CreateTransfer checks that the customer exists and that the recipient
// belongs to them, then saves the transfer as PENDING.
//
// Returns ErrCustomerNotFound or ErrRecipientNotFound if a check fails.
func (s *Store) CreateTransfer(ctx context.Context, nt NewTransfer) (Transfer, error) {
	var customerExists bool
	err := s.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM customers WHERE id = $1)`,
		nt.CustomerID,
	).Scan(&customerExists)
	if err != nil {
		return Transfer{}, fmt.Errorf("checking customer: %w", err)
	}
	if !customerExists {
		return Transfer{}, ErrCustomerNotFound
	}

	var recipientBelongs bool
	err = s.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM recipients WHERE id = $1 AND customer_id = $2)`,
		nt.RecipientID, nt.CustomerID,
	).Scan(&recipientBelongs)
	if err != nil {
		return Transfer{}, fmt.Errorf("checking recipient: %w", err)
	}
	if !recipientBelongs {
		return Transfer{}, ErrRecipientNotFound
	}

	// $1, $2, ... are placeholders. pgx sends the values separately from the
	// SQL text, so a value can never be run as SQL. This is what prevents SQL
	// injection; never build a query by gluing strings together.
	//
	// Cents are turned back into dollars in SQL ($3::numeric / 100), which is
	// exact because NUMERIC is a decimal type.
	//
	// Even if a recipient were deleted between the check above and this
	// INSERT, the composite foreign key in the schema would still refuse a
	// recipient that does not belong to the customer.
	row := s.pool.QueryRow(ctx, `
		INSERT INTO transfers (customer_id, recipient_id, amount, fee, total, status)
		VALUES ($1, $2, $3::numeric / 100, $4::numeric / 100, $5::numeric / 100, 'PENDING')
		RETURNING `+transferColumns,
		nt.CustomerID, nt.RecipientID, int64(nt.Amount), int64(nt.Fee), int64(nt.Total),
	)
	t, err := scanTransfer(row)
	if err != nil {
		return Transfer{}, fmt.Errorf("inserting transfer: %w", err)
	}
	return t, nil
}

// GetTransfer returns one transfer, or ErrTransferNotFound.
func (s *Store) GetTransfer(ctx context.Context, id int64) (Transfer, error) {
	row := s.pool.QueryRow(ctx,
		`SELECT `+transferColumns+` FROM transfers WHERE id = $1`, id)
	t, err := scanTransfer(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Transfer{}, ErrTransferNotFound
	}
	if err != nil {
		return Transfer{}, fmt.Errorf("getting transfer %d: %w", id, err)
	}
	return t, nil
}

// CancelTransfer changes a PENDING transfer to CANCELLED.
//
// Returns ErrTransferNotFound if there is no such transfer, or a
// *NotPendingError if the transfer exists but is not PENDING.
func (s *Store) CancelTransfer(ctx context.Context, id int64) (Transfer, error) {
	// The check and the change happen in ONE statement: the row is only
	// updated if it is still PENDING at the moment PostgreSQL writes it.
	//
	// The obvious alternative, "SELECT the status, check it in Go, then
	// UPDATE", has a race condition: two cancel requests could both read
	// PENDING before either writes, and both would succeed. Here PostgreSQL
	// locks the row while updating it, so the second request re-checks the
	// WHERE clause, sees CANCELLED, and updates nothing.
	row := s.pool.QueryRow(ctx, `
		UPDATE transfers
		SET status = 'CANCELLED', updated_at = now()
		WHERE id = $1 AND status = 'PENDING'
		RETURNING `+transferColumns, id)
	t, err := scanTransfer(row)
	if err == nil {
		return t, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Transfer{}, fmt.Errorf("cancelling transfer %d: %w", id, err)
	}

	// No row was updated: either the transfer does not exist, or it is not
	// PENDING. Look it up to tell the caller which.
	var status Status
	err = s.pool.QueryRow(ctx,
		`SELECT status FROM transfers WHERE id = $1`, id).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return Transfer{}, ErrTransferNotFound
	}
	if err != nil {
		return Transfer{}, fmt.Errorf("checking transfer %d: %w", id, err)
	}
	return Transfer{}, &NotPendingError{Status: status}
}

// ListCustomerTransfers returns a customer's transfers, newest first. If
// status is not empty, only transfers with that status are returned.
//
// Returns ErrCustomerNotFound if the customer does not exist, so the API can
// tell "unknown customer" (404) apart from "customer with no transfers"
// (an empty list).
func (s *Store) ListCustomerTransfers(ctx context.Context, customerID int64, status Status) ([]Transfer, error) {
	var customerExists bool
	err := s.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM customers WHERE id = $1)`, customerID,
	).Scan(&customerExists)
	if err != nil {
		return nil, fmt.Errorf("checking customer: %w", err)
	}
	if !customerExists {
		return nil, ErrCustomerNotFound
	}

	// ($2 = '' OR status = $2) makes the filter optional with a single query:
	// an empty status matches every row.
	//
	// id DESC breaks ties between transfers created at the same moment, so
	// the order is always the same.
	rows, err := s.pool.Query(ctx, `
		SELECT `+transferColumns+`
		FROM transfers
		WHERE customer_id = $1
		  AND ($2 = '' OR status = $2)
		ORDER BY created_at DESC, id DESC`,
		customerID, string(status))
	if err != nil {
		return nil, fmt.Errorf("listing transfers: %w", err)
	}
	// Always close rows, or the connection is never returned to the pool.
	defer rows.Close()

	// Start with an empty slice, not nil: it encodes to [] in JSON, while a
	// nil slice would encode to null.
	transfers := []Transfer{}
	for rows.Next() {
		t, err := scanTransfer(rows)
		if err != nil {
			return nil, fmt.Errorf("reading transfer: %w", err)
		}
		transfers = append(transfers, t)
	}
	// rows.Err reports an error that stopped the loop early, such as a lost
	// connection. Without this check we could return a half-read list.
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing transfers: %w", err)
	}
	return transfers, nil
}
