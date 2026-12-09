# Wiremit Transfers Service

The first version of Wiremit's transfers service: customers send USD to
recipients they have saved. Wiremit charges 3% of the amount, with a minimum
fee of USD 2.00, and amounts must be between USD 10 and USD 1,000.

Built with **Go 1.25**, **PostgreSQL 16** and **Docker Compose**.

## Quick start

You need [Docker](https://docs.docker.com/get-docker/) with Docker Compose.

```bash
cp .env.example .env
docker compose up --build
```

This starts PostgreSQL, loads the schema and sample data, and starts the API on
<http://localhost:8080> once the database is ready. Check it is up:

```bash
curl http://localhost:8080/health
# {"status":"ok"}
```

To stop, press Ctrl+C. To start again from a fresh database, run
`docker compose down -v` first: the `-v` deletes the stored data, so the schema
and sample data are loaded again.

If port 5432 or 8080 is already in use on your machine, change
`DB_HOST_PORT` or `API_HOST_PORT` in `.env`.

## Trying the API

The sample data has 4 customers. Recipients 1 and 2 belong to customer 1,
recipient 3 to customer 2, recipient 4 to customer 3 and recipient 5 to
customer 4. Customer 4 has never sent a transfer.

```bash
# Create a transfer (201 Created)
curl -X POST http://localhost:8080/transfers \
  -H 'Content-Type: application/json' \
  -d '{"customerId": 1, "recipientId": 1, "amount": 100}'

# Invalid ones (400): amount too small, then a recipient that belongs to customer 2
curl -X POST http://localhost:8080/transfers \
  -H 'Content-Type: application/json' \
  -d '{"customerId": 1, "recipientId": 1, "amount": 5}'
curl -X POST http://localhost:8080/transfers \
  -H 'Content-Type: application/json' \
  -d '{"customerId": 1, "recipientId": 3, "amount": 50}'

# Get one transfer (404 if it does not exist)
curl http://localhost:8080/transfers/1

# Cancel a PENDING transfer (200), then try again (409 Conflict)
curl -X PATCH http://localhost:8080/transfers/1/cancel
curl -X PATCH http://localhost:8080/transfers/1/cancel

# A customer's transfers, newest first, optionally filtered by status
curl http://localhost:8080/customers/1/transfers
curl 'http://localhost:8080/customers/1/transfers?status=PAID'
```

| Endpoint | Success | Errors |
|---|---|---|
| `GET /health` | 200 `{"status":"ok"}` | 503 if the database cannot be reached |
| `POST /transfers` | 201 with the new transfer | 400 with every problem listed in `details` |
| `GET /transfers/{id}` | 200 with the transfer | 400 bad id, 404 not found |
| `PATCH /transfers/{id}/cancel` | 200 with the cancelled transfer | 400 bad id, 404 not found, 409 not PENDING |
| `GET /customers/{id}/transfers` | 200 with a list (`[]` if none) | 400 bad id or status, 404 unknown customer |

Money is returned as JSON numbers with two decimal places, for example
`"total": 257.50`.

## Running the reports

The three queries for Task 1 are in [`db/queries.sql`](db/queries.sql). With
the stack running:

```bash
docker compose exec -T db sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB"' < db/queries.sql
```

## Running the tests

The easiest way needs only Docker, on any operating system. It starts the
database if it is not already running, then runs every test inside a
container:

```bash
docker compose --profile test run --rm test
```

The API tests send real HTTP requests to the API backed by a real PostgreSQL
database, so the SQL is tested too. Docker Compose creates a separate, empty
`wiremit_test` database for them, so the tests never touch the data in the
main database.

If you have Go installed, you can also run the tests directly. The fee and
money tests need nothing else:

```bash
go test ./...
```

For the API tests too, start the stack and point the tests at the test
database (use the password from your `.env`). This is bash syntax; on Windows
use Git Bash or WSL:

```bash
TEST_DATABASE_URL='postgres://wiremit:change-me-locally@localhost:5432/wiremit_test?sslmode=disable' go test -race ./...
```

Without `TEST_DATABASE_URL` the API tests are skipped, not failed.

GitHub Actions ([`.github/workflows/ci.yml`](.github/workflows/ci.yml)) runs on
every push. One job checks formatting, runs `go vet` and runs every test
against a PostgreSQL service container. A second job builds the Docker image,
starts the whole stack with Docker Compose, calls the API, runs the report
queries and runs the tests with the Docker command above.

## Project layout

```
cmd/api/            main: reads config, connects to the database, starts the HTTP server
internal/api/       HTTP handlers, request validation and the API tests
internal/store/     every SQL query the API runs
internal/fee/       the fixed fee calculation (Task 2) and its unit tests
internal/money/     exact conversion between "66.67" and 6667 cents
internal/config/    reads settings from environment variables
db/schema.sql       tables, constraints and indexes
db/seed.sql         sample data
db/queries.sql      the three reports
db/test-db.sql      creates the empty test database
```

## Where I chose to focus, and why

I focused on **backend**: a clean, well-validated API with thorough tests. The
API carries the most marks, and it is where mistakes cost a payments company
the most, so I spent my time on correctness:

- **Money is never a floating-point number.** Amounts are read from JSON as
  text, converted to whole cents (`int64`), stored as `NUMERIC(12, 2)`, and
  written back with exactly two decimals.
- **Cancelling is safe under concurrency.** The status check and the update
  are one SQL statement (`UPDATE ... WHERE status = 'PENDING'`), so two cancel
  requests at the same moment cannot both succeed. A test fires 20 at once and
  checks that exactly one wins.
- **The database enforces the rules too.** CHECK constraints cover the amount
  range, the status values and `total = amount + fee`, and a composite foreign
  key guarantees that a transfer's recipient belongs to its customer, even if
  the API had a bug.
- **Clear validation.** Every problem with a request is reported at once, a
  misspelt field is rejected instead of silently ignored, and database errors
  are logged but never shown to clients.
- **Tests run against a real database,** covering every endpoint, every
  invalid-input case I could think of, and the concurrent cancel.

## Task 2: what was wrong with the fee function

The original Python function had four bugs, fixed in
[`internal/fee/fee.go`](internal/fee/fee.go):

1. `amount * 0.3` charges 30%, not 3%.
2. `fee == 2` compares instead of assigning, so the minimum fee never applied.
3. `round(fee)` rounds to whole dollars (and rounds halves to even), not to
   cents.
4. It used floating-point numbers for money. The fix uses whole cents and
   rounds halves up with integer arithmetic.

## Assumptions

- **Currency** is always USD, so it is not stored per transfer. Responses
  include `"currency": "USD"`.
- **Rounding:** the fee is rounded to the nearest cent, with halves rounding
  up (USD 108.50 gives a fee of USD 3.26).
- **Amounts** can have at most two decimal places. `10.005` is rejected rather
  than rounded, because silently changing what the customer asked to send is
  worse than asking them to fix it.
- **An unknown customer, or a recipient that is not theirs,** returns 400 on
  `POST /transfers`, because the brief groups these checks with invalid input.
- **`GET /customers/{id}/transfers`** returns 404 for a customer that does not
  exist, and an empty list for a customer with no transfers. The `status`
  filter ignores letter case and rejects unknown values with 400.
- **Report (b)** counts PENDING and PAID transfers and leaves out FAILED and
  CANCELLED ones, because no money moved and no fee was earned for those.
- **Sample data dates** are relative to when the database is created, so the
  reports always show results. Transfers dated "this month" are within the
  last day, so on the first day of a month some of them fall in the previous
  month.

## What I would do next

- **Authentication:** right now any caller can act for any customer. The
  customer should come from a verified token, not from the request body.
- **Idempotency keys** on `POST /transfers`, so a client that retries after a
  timeout cannot create the same transfer twice.
- **Pagination** on the list endpoint, since a customer's history grows
  without limit.
- **Database migrations** with a tool such as goose or golang-migrate,
  instead of loading `schema.sql` once.
- **Status history:** an audit table recording every status change, who made
  it and when, which a payments service needs for support and compliance.
- **Endpoints for the rest of the lifecycle:** marking transfers PAID or
  FAILED, and managing customers and recipients.
- **An OpenAPI description** of the API, so clients can generate code and
  reviewers can try it in a browser.

## Not finished

Everything in Tasks 1 to 4 is done. Task 5 is the live presentation.
