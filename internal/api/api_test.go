package api

// These tests send real HTTP requests to the API, which talks to a real
// PostgreSQL database. That way they test the SQL too, which is where the
// important rules live (ownership checks, the safe cancel).
//
// They need a database whose contents can be thrown away. Set
// TEST_DATABASE_URL to point at one, for example:
//
//	TEST_DATABASE_URL=postgres://wiremit:wiremit@localhost:5432/wiremit_test?sslmode=disable go test ./...
//
// Without TEST_DATABASE_URL these tests are skipped, so "go test ./..."
// still runs the fee and money tests on a machine with no database.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MrRings/graduate-wireremit/internal/store"
)

// newTestServer resets the test database to the schema and sample data,
// then starts the API on a random local port. Every test calls it, so each
// test starts from the same known data and cannot be affected by another.
func newTestServer(t *testing.T) (*httptest.Server, *pgxpool.Pool) {
	t.Helper()

	dbURL := os.Getenv("TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping API tests that need PostgreSQL")
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatalf("connecting to test database: %v", err)
	}
	// t.Cleanup runs when the test finishes, pass or fail.
	t.Cleanup(pool.Close)

	// Run the same SQL files Docker uses, so the tests check the real schema.
	for _, file := range []string{"../../db/schema.sql", "../../db/seed.sql"} {
		sql, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("reading %s: %v", file, err)
		}
		if _, err := pool.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("running %s: %v", file, err)
		}
	}

	// Throw request logs away, so test output stays readable.
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := httptest.NewServer(NewServer(store.New(pool), logger))
	t.Cleanup(srv.Close)
	return srv, pool
}

// do sends a request and returns the status code and the decoded JSON body.
func do(t *testing.T, srv *httptest.Server, method, path, body string) (int, map[string]any) {
	t.Helper()
	status, raw := doRaw(t, srv, method, path, body)
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s %s: response is not a JSON object: %s", method, path, raw)
	}
	return status, out
}

// doRaw sends a request and returns the status code and the raw body.
func doRaw(t *testing.T, srv *httptest.Server, method, path, body string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, raw
}

// ---------------------------------------------------------------------------
// GET /health
// ---------------------------------------------------------------------------

func TestHealth(t *testing.T) {
	srv, _ := newTestServer(t)

	status, body := do(t, srv, "GET", "/health", "")
	if status != http.StatusOK || body["status"] != "ok" {
		t.Fatalf("got %d %v, want 200 {status: ok}", status, body)
	}
}

func TestHealthReportsUnreachableDatabase(t *testing.T) {
	_, pool := newTestServer(t)

	// Start a second server whose pool is already closed, so every query
	// fails as if the database were down.
	deadPool, err := pgxpool.New(context.Background(), pool.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	deadPool.Close()
	srv := httptest.NewServer(NewServer(store.New(deadPool), slog.New(slog.NewTextHandler(io.Discard, nil))))
	defer srv.Close()

	status, body := do(t, srv, "GET", "/health", "")
	if status != http.StatusServiceUnavailable || body["status"] != "error" {
		t.Fatalf("got %d %v, want 503 {status: error}", status, body)
	}
}

// ---------------------------------------------------------------------------
// POST /transfers
// ---------------------------------------------------------------------------

func TestCreateTransfer(t *testing.T) {
	srv, _ := newTestServer(t)

	// Customer 1 owns recipient 1 in the sample data.
	status, body := do(t, srv, "POST", "/transfers",
		`{"customerId": 1, "recipientId": 1, "amount": 250.00}`)

	if status != http.StatusCreated {
		t.Fatalf("got status %d, want 201; body: %v", status, body)
	}
	// JSON numbers decode into float64 in a map[string]any. That is fine for
	// comparing in a test; the API itself never uses floats.
	want := map[string]any{
		"customerId":  1.0,
		"recipientId": 1.0,
		"amount":      250.0,
		"fee":         7.5, // 3% of 250
		"total":       257.5,
		"currency":    "USD",
		"status":      "PENDING",
	}
	for k, v := range want {
		if body[k] != v {
			t.Errorf("%s = %v, want %v", k, body[k], v)
		}
	}

	// The new transfer can be fetched by its id.
	id := int(body["id"].(float64))
	status, got := do(t, srv, "GET", "/transfers/"+strconv.Itoa(id), "")
	if status != http.StatusOK || got["total"] != 257.5 {
		t.Fatalf("GET after create: got %d %v", status, got)
	}
}

func TestCreateTransferMoneyIsExact(t *testing.T) {
	srv, _ := newTestServer(t)

	// Check the exact text of the response, not a float: 66.67 must come
	// back as 66.67 and the minimum fee as 2.00.
	status, raw := doRaw(t, srv, "POST", "/transfers",
		`{"customerId": 1, "recipientId": 1, "amount": 66.67}`)
	if status != http.StatusCreated {
		t.Fatalf("got status %d, want 201; body: %s", status, raw)
	}
	for _, want := range []string{`"amount":66.67`, `"fee":2.00`, `"total":68.67`} {
		if !bytes.Contains(raw, []byte(want)) {
			t.Errorf("response %s does not contain %s", raw, want)
		}
	}
}

func TestCreateTransferAcceptsBoundaryAmounts(t *testing.T) {
	srv, _ := newTestServer(t)

	for _, amount := range []string{"10", "10.00", "1000", "1000.00"} {
		status, body := do(t, srv, "POST", "/transfers",
			`{"customerId": 1, "recipientId": 1, "amount": `+amount+`}`)
		if status != http.StatusCreated {
			t.Errorf("amount %s: got %d %v, want 201", amount, status, body)
		}
	}
}

// TestCreateTransferRejectsInvalidInput is the invalid-input test the brief
// asks for, covering every way a request can be wrong.
func TestCreateTransferRejectsInvalidInput(t *testing.T) {
	srv, _ := newTestServer(t)

	tests := []struct {
		name    string
		body    string
		wantMsg string // part of the error text we expect to see
	}{
		{"amount below 10", `{"customerId":1,"recipientId":1,"amount":9.99}`, "between 10.00 and 1000.00"},
		{"amount above 1000", `{"customerId":1,"recipientId":1,"amount":1000.01}`, "between 10.00 and 1000.00"},
		{"zero amount", `{"customerId":1,"recipientId":1,"amount":0}`, "between 10.00 and 1000.00"},
		{"negative amount", `{"customerId":1,"recipientId":1,"amount":-50}`, "at most 2 decimal places"},
		{"fraction of a cent", `{"customerId":1,"recipientId":1,"amount":10.005}`, "at most 2 decimal places"},
		{"amount as words", `{"customerId":1,"recipientId":1,"amount":"fifty"}`, "amount must be a number"},
		{"missing amount", `{"customerId":1,"recipientId":1}`, "amount is required"},
		{"missing customer", `{"recipientId":1,"amount":50}`, "customerId is required"},
		{"missing recipient", `{"customerId":1,"amount":50}`, "recipientId is required"},
		{"customer id zero", `{"customerId":0,"recipientId":1,"amount":50}`, "customerId must be a positive"},
		{"customer id as text", `{"customerId":"one","recipientId":1,"amount":50}`, "customerId has the wrong type"},
		{"customer id with decimals", `{"customerId":1.5,"recipientId":1,"amount":50}`, "customerId has the wrong type"},
		{"customer does not exist", `{"customerId":999,"recipientId":1,"amount":50}`, "customer 999 does not exist"},
		// Recipient 3 belongs to customer 2, not customer 1.
		{"recipient of another customer", `{"customerId":1,"recipientId":3,"amount":50}`, "recipient 3 does not belong to customer 1"},
		{"recipient does not exist", `{"customerId":1,"recipientId":999,"amount":50}`, "recipient 999 does not belong to customer 1"},
		{"misspelt field", `{"customerId":1,"recipientId":1,"ammount":50}`, `unknown field`},
		{"empty body", ``, "request body is empty"},
		{"broken JSON", `{"customerId":1,`, "not valid JSON"},
		{"JSON array", `[1,2,3]`, "must be a JSON object"},
		{"two objects", `{"customerId":1,"recipientId":1,"amount":50}{}`, "single JSON object"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			status, raw := doRaw(t, srv, "POST", "/transfers", tc.body)
			if status != http.StatusBadRequest {
				t.Fatalf("got status %d, want 400; body: %s", status, raw)
			}
			if !strings.Contains(string(raw), tc.wantMsg) {
				t.Errorf("body %s does not mention %q", raw, tc.wantMsg)
			}
		})
	}
}

func TestCreateTransferReportsEveryProblem(t *testing.T) {
	srv, _ := newTestServer(t)

	status, body := do(t, srv, "POST", "/transfers", `{}`)
	if status != http.StatusBadRequest {
		t.Fatalf("got %d, want 400", status)
	}
	details, _ := body["details"].([]any)
	if len(details) != 3 {
		t.Errorf("details = %v, want 3 problems (customerId, recipientId, amount)", details)
	}
}

// ---------------------------------------------------------------------------
// GET /transfers/{id}
// ---------------------------------------------------------------------------

func TestGetTransfer(t *testing.T) {
	srv, _ := newTestServer(t)

	// Transfer 4 in the sample data: customer 1, USD 1000, PAID.
	status, body := do(t, srv, "GET", "/transfers/4", "")
	if status != http.StatusOK {
		t.Fatalf("got %d, want 200", status)
	}
	if body["status"] != "PAID" || body["amount"] != 1000.0 || body["fee"] != 30.0 {
		t.Errorf("got %v, want the PAID USD 1000 transfer", body)
	}
}

func TestGetTransferNotFound(t *testing.T) {
	srv, _ := newTestServer(t)

	status, body := do(t, srv, "GET", "/transfers/999999", "")
	if status != http.StatusNotFound {
		t.Fatalf("got %d %v, want 404", status, body)
	}
}

func TestGetTransferBadID(t *testing.T) {
	srv, _ := newTestServer(t)

	for _, id := range []string{"abc", "0", "-1", "1.5"} {
		status, _ := do(t, srv, "GET", "/transfers/"+id, "")
		if status != http.StatusBadRequest {
			t.Errorf("id %q: got %d, want 400", id, status)
		}
	}
}

// ---------------------------------------------------------------------------
// PATCH /transfers/{id}/cancel
// ---------------------------------------------------------------------------

func TestCancelTransfer(t *testing.T) {
	srv, _ := newTestServer(t)

	// Transfer 1 is PENDING in the sample data.
	status, body := do(t, srv, "PATCH", "/transfers/1/cancel", "")
	if status != http.StatusOK || body["status"] != "CANCELLED" {
		t.Fatalf("got %d %v, want 200 CANCELLED", status, body)
	}

	// The change is saved.
	_, got := do(t, srv, "GET", "/transfers/1", "")
	if got["status"] != "CANCELLED" {
		t.Errorf("after cancel, status = %v, want CANCELLED", got["status"])
	}

	// Cancelling again is a conflict: it is no longer PENDING.
	status, body = do(t, srv, "PATCH", "/transfers/1/cancel", "")
	if status != http.StatusConflict {
		t.Errorf("second cancel: got %d %v, want 409", status, body)
	}
}

func TestCancelTransferNotPending(t *testing.T) {
	srv, _ := newTestServer(t)

	// Sample data: 4 is PAID, 8 is FAILED, 9 is CANCELLED.
	for _, id := range []string{"4", "8", "9"} {
		status, body := do(t, srv, "PATCH", "/transfers/"+id+"/cancel", "")
		if status != http.StatusConflict {
			t.Errorf("transfer %s: got %d %v, want 409", id, status, body)
		}
	}

	// The PAID transfer must be unchanged.
	_, got := do(t, srv, "GET", "/transfers/4", "")
	if got["status"] != "PAID" {
		t.Errorf("transfer 4 status = %v, want PAID", got["status"])
	}
}

func TestCancelTransferNotFound(t *testing.T) {
	srv, _ := newTestServer(t)

	status, _ := do(t, srv, "PATCH", "/transfers/999999/cancel", "")
	if status != http.StatusNotFound {
		t.Errorf("got %d, want 404", status)
	}
}

// TestCancelTransferConcurrently sends 20 cancel requests for the same
// transfer at the same time. Exactly one may succeed. If the cancel were
// written as "read the status, then update", several could succeed.
func TestCancelTransferConcurrently(t *testing.T) {
	srv, _ := newTestServer(t)

	const requests = 20
	var wg sync.WaitGroup
	statuses := make(chan int, requests)

	for range requests {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequest("PATCH", srv.URL+"/transfers/2/cancel", nil)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
			statuses <- resp.StatusCode
		}()
	}
	wg.Wait()
	close(statuses)

	counts := map[int]int{}
	for s := range statuses {
		counts[s]++
	}
	if counts[http.StatusOK] != 1 || counts[http.StatusConflict] != requests-1 {
		t.Errorf("got %v, want exactly one 200 and %d 409s", counts, requests-1)
	}
}

// ---------------------------------------------------------------------------
// GET /customers/{id}/transfers
// ---------------------------------------------------------------------------

// list calls the list endpoint and returns the status and the transfers.
func list(t *testing.T, srv *httptest.Server, path string) (int, []map[string]any) {
	t.Helper()
	status, raw := doRaw(t, srv, "GET", path, "")
	var out []map[string]any
	if status == http.StatusOK {
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("response is not a JSON array: %s", raw)
		}
	}
	return status, out
}

func TestListCustomerTransfersNewestFirst(t *testing.T) {
	srv, _ := newTestServer(t)

	// Customer 1 has transfers 1, 4, 5, 9 and 10 in the sample data.
	status, transfers := list(t, srv, "/customers/1/transfers")
	if status != http.StatusOK || len(transfers) != 5 {
		t.Fatalf("got %d with %d transfers, want 200 with 5", status, len(transfers))
	}
	// createdAt is an RFC 3339 time in UTC, so comparing the text compares
	// the times.
	for i := 1; i < len(transfers); i++ {
		prev, cur := transfers[i-1]["createdAt"].(string), transfers[i]["createdAt"].(string)
		if prev < cur {
			t.Errorf("transfer %d (%s) is newer than the one before it (%s)", i, cur, prev)
		}
	}
	for _, tr := range transfers {
		if tr["customerId"] != 1.0 {
			t.Errorf("got a transfer for customer %v", tr["customerId"])
		}
	}
}

func TestListCustomerTransfersStatusFilter(t *testing.T) {
	srv, _ := newTestServer(t)

	// Customer 1 has three PAID transfers: 4, 5 and 10. Lower case works too.
	for _, q := range []string{"PAID", "paid"} {
		status, transfers := list(t, srv, "/customers/1/transfers?status="+q)
		if status != http.StatusOK || len(transfers) != 3 {
			t.Fatalf("status=%s: got %d with %d transfers, want 200 with 3", q, status, len(transfers))
		}
		for _, tr := range transfers {
			if tr["status"] != "PAID" {
				t.Errorf("status=%s returned a %v transfer", q, tr["status"])
			}
		}
	}
}

func TestListCustomerTransfersInvalidStatus(t *testing.T) {
	srv, _ := newTestServer(t)

	status, _ := list(t, srv, "/customers/1/transfers?status=DONE")
	if status != http.StatusBadRequest {
		t.Errorf("got %d, want 400", status)
	}
}

func TestListCustomerTransfersEmptyAndUnknown(t *testing.T) {
	srv, _ := newTestServer(t)

	// Customer 4 exists but has never sent a transfer: an empty list, not
	// null and not an error.
	status, raw := doRaw(t, srv, "GET", "/customers/4/transfers", "")
	if status != http.StatusOK || strings.TrimSpace(string(raw)) != "[]" {
		t.Errorf("customer 4: got %d %s, want 200 []", status, raw)
	}

	// Customer 999 does not exist.
	status, _ = list(t, srv, "/customers/999/transfers")
	if status != http.StatusNotFound {
		t.Errorf("customer 999: got %d, want 404", status)
	}
}
