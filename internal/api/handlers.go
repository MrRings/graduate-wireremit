package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/MrRings/graduate-wireremit/internal/fee"
	"github.com/MrRings/graduate-wireremit/internal/money"
	"github.com/MrRings/graduate-wireremit/internal/store"
)

// The allowed range for a transfer amount: USD 10.00 to USD 1,000.00.
const (
	minAmount money.Cents = 1000
	maxAmount money.Cents = 100000
)

// GET /health
//
// Returns {"status": "ok"} if the database answers, or 503 Service
// Unavailable if it does not. Tools like Docker and load balancers call this
// to decide whether the service is working.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	// Don't let a hung database make the health check hang too.
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	if err := s.store.Ping(ctx); err != nil {
		s.logger.Error("health check: database unreachable", "error", err)
		s.writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"status": "error",
			"error":  "database unreachable",
		})
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// createTransferRequest is the JSON body of POST /transfers.
//
// The fields are pointers so we can tell "missing" (nil) apart from zero.
// Amount is a json.Number, which keeps the number's original text (like
// "66.67") instead of turning it into a float64.
type createTransferRequest struct {
	CustomerID  *int64       `json:"customerId"`
	RecipientID *int64       `json:"recipientId"`
	Amount      *json.Number `json:"amount"`
}

// POST /transfers
func (s *Server) handleCreateTransfer(w http.ResponseWriter, r *http.Request) {
	var req createTransferRequest
	if msg := decodeJSON(w, r, &req); msg != "" {
		s.writeError(w, http.StatusBadRequest, msg)
		return
	}

	// Collect every problem, so the client can fix them all at once
	// instead of one request at a time.
	var problems []string

	if req.CustomerID == nil {
		problems = append(problems, "customerId is required")
	} else if *req.CustomerID <= 0 {
		problems = append(problems, "customerId must be a positive whole number")
	}

	if req.RecipientID == nil {
		problems = append(problems, "recipientId is required")
	} else if *req.RecipientID <= 0 {
		problems = append(problems, "recipientId must be a positive whole number")
	}

	var amount money.Cents
	if req.Amount == nil {
		problems = append(problems, "amount is required")
	} else if a, err := money.Parse(req.Amount.String()); err != nil {
		problems = append(problems, err.Error())
	} else if a < minAmount || a > maxAmount {
		problems = append(problems, fmt.Sprintf(
			"amount must be between %s and %s USD", minAmount, maxAmount))
	} else {
		amount = a
	}

	if len(problems) > 0 {
		s.writeError(w, http.StatusBadRequest, "invalid request", problems...)
		return
	}

	// The input is valid: work out the money. Fee is the fixed function from
	// Task 2; the customer pays the amount plus the fee.
	feeCents := money.Cents(fee.Calculate(int64(amount)))
	t, err := s.store.CreateTransfer(r.Context(), store.NewTransfer{
		CustomerID:  *req.CustomerID,
		RecipientID: *req.RecipientID,
		Amount:      amount,
		Fee:         feeCents,
		Total:       amount + feeCents,
	})

	switch {
	case errors.Is(err, store.ErrCustomerNotFound):
		s.writeError(w, http.StatusBadRequest, "invalid request",
			fmt.Sprintf("customer %d does not exist", *req.CustomerID))
	case errors.Is(err, store.ErrRecipientNotFound):
		s.writeError(w, http.StatusBadRequest, "invalid request",
			fmt.Sprintf("recipient %d does not belong to customer %d", *req.RecipientID, *req.CustomerID))
	case err != nil:
		s.writeInternalError(w, r, err)
	default:
		// 201 Created, plus a Location header pointing at the new transfer.
		w.Header().Set("Location", fmt.Sprintf("/transfers/%d", t.ID))
		s.writeJSON(w, http.StatusCreated, t)
	}
}

// GET /transfers/{id}
func (s *Server) handleGetTransfer(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r, "id", "transfer id")
	if !ok {
		return
	}

	t, err := s.store.GetTransfer(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrTransferNotFound):
		s.writeError(w, http.StatusNotFound, fmt.Sprintf("transfer %d not found", id))
	case err != nil:
		s.writeInternalError(w, r, err)
	default:
		s.writeJSON(w, http.StatusOK, t)
	}
}

// PATCH /transfers/{id}/cancel
func (s *Server) handleCancelTransfer(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r, "id", "transfer id")
	if !ok {
		return
	}

	t, err := s.store.CancelTransfer(r.Context(), id)

	// errors.As checks whether err is a *store.NotPendingError and, if so,
	// puts it in notPending so we can read its Status.
	var notPending *store.NotPendingError
	switch {
	case errors.Is(err, store.ErrTransferNotFound):
		s.writeError(w, http.StatusNotFound, fmt.Sprintf("transfer %d not found", id))
	case errors.As(err, &notPending):
		// 409 Conflict: the request is valid, but clashes with the
		// transfer's current state.
		s.writeError(w, http.StatusConflict, fmt.Sprintf(
			"transfer %d cannot be cancelled because it is %s; only PENDING transfers can be cancelled",
			id, notPending.Status))
	case err != nil:
		s.writeInternalError(w, r, err)
	default:
		s.writeJSON(w, http.StatusOK, t)
	}
}

// GET /customers/{id}/transfers?status=PENDING
func (s *Server) handleListCustomerTransfers(w http.ResponseWriter, r *http.Request) {
	customerID, ok := s.pathID(w, r, "id", "customer id")
	if !ok {
		return
	}

	// The filter is optional. Accept any letter case (?status=pending), but
	// reject values that are not a real status instead of silently
	// returning an empty list.
	status := store.Status(strings.ToUpper(r.URL.Query().Get("status")))
	if status != "" && !status.Valid() {
		s.writeError(w, http.StatusBadRequest,
			"status must be one of PENDING, PAID, FAILED, CANCELLED")
		return
	}

	transfers, err := s.store.ListCustomerTransfers(r.Context(), customerID, status)
	switch {
	case errors.Is(err, store.ErrCustomerNotFound):
		s.writeError(w, http.StatusNotFound, fmt.Sprintf("customer %d not found", customerID))
	case err != nil:
		s.writeInternalError(w, r, err)
	default:
		s.writeJSON(w, http.StatusOK, transfers)
	}
}

// decodeJSON reads the request body into dst. It returns "" on success, or a
// message saying what is wrong, in words a client can act on.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) string {
	// Refuse bodies over 1 MB, so a huge request cannot use up memory.
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)

	dec := json.NewDecoder(r.Body)
	// A misspelt field like "ammount" is an error instead of being ignored.
	dec.DisallowUnknownFields()

	err := dec.Decode(dst)
	if err != nil {
		var syntaxErr *json.SyntaxError
		var typeErr *json.UnmarshalTypeError
		var tooBig *http.MaxBytesError
		switch {
		case errors.Is(err, io.EOF):
			return "request body is empty; send a JSON object"
		case errors.As(err, &syntaxErr), errors.Is(err, io.ErrUnexpectedEOF):
			return "request body is not valid JSON"
		case errors.As(err, &typeErr):
			// For example {"customerId": "abc"} or {"customerId": 1.5}.
			if typeErr.Field != "" {
				return fmt.Sprintf("%s has the wrong type; expected a %s", typeErr.Field, jsonTypeName(typeErr.Type.String()))
			}
			return "request body must be a JSON object"
		case errors.As(err, &tooBig):
			return "request body is too large"
		case strings.Contains(err.Error(), "invalid number literal"):
			// A json.Number field (amount) was given text like "fifty".
			return "amount must be a number, like 150.25"
		case strings.HasPrefix(err.Error(), "json: unknown field "):
			// encoding/json has no named error type for this case.
			return "unknown field " + strings.TrimPrefix(err.Error(), "json: unknown field ")
		default:
			return "request body could not be read: " + err.Error()
		}
	}

	// Only one JSON object is allowed: {"a":1}{"b":2} is rejected.
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return "request body must contain a single JSON object"
	}
	return ""
}

// jsonTypeName turns a Go type name from a decode error into a word a client
// understands: "int64" becomes "whole number".
func jsonTypeName(goType string) string {
	switch goType {
	case "int64":
		return "whole number"
	case "json.Number":
		return "number"
	default:
		return goType
	}
}
