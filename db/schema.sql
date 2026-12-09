-- =============================================================================
-- Wiremit transfers service: database schema (PostgreSQL)
--
-- Three tables:
--   customers  - people who send money
--   recipients - people a customer has saved to send money to
--   transfers  - one row per money transfer
--
-- Money is stored as NUMERIC(12, 2), never as FLOAT or REAL. Floating-point
-- types cannot store most decimal values exactly (0.1 + 0.2 is not 0.3), so
-- they are unsafe for money. NUMERIC is exact.
-- =============================================================================

-- Make the script safe to run more than once in development: drop the tables
-- in reverse dependency order (transfers depends on recipients, which depends
-- on customers).
DROP TABLE IF EXISTS transfers;
DROP TABLE IF EXISTS recipients;
DROP TABLE IF EXISTS customers;

-- -----------------------------------------------------------------------------
-- customers
-- -----------------------------------------------------------------------------
CREATE TABLE customers (
    -- GENERATED ALWAYS AS IDENTITY is the modern, SQL-standard way to get an
    -- auto-incrementing id in PostgreSQL (preferred over the older SERIAL).
    id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,

    -- CHECK stops empty or whitespace-only names from being saved.
    full_name   TEXT NOT NULL CHECK (length(trim(full_name)) > 0),

    -- UNIQUE: two customers cannot share an email address.
    email       TEXT NOT NULL UNIQUE CHECK (position('@' IN email) > 1),

    -- TIMESTAMPTZ stores an exact moment in time (converted to UTC). Plain
    -- TIMESTAMP has no time zone and becomes ambiguous across servers.
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- -----------------------------------------------------------------------------
-- recipients: each recipient belongs to exactly one customer
-- -----------------------------------------------------------------------------
CREATE TABLE recipients (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,

    -- Foreign key: every recipient must point at a real customer. With the
    -- default ON DELETE behaviour (NO ACTION), a customer who still has
    -- recipients cannot be deleted by accident.
    customer_id   BIGINT NOT NULL REFERENCES customers (id),

    full_name     TEXT NOT NULL CHECK (length(trim(full_name)) > 0),
    phone_number  TEXT NOT NULL,

    -- ISO 3166-1 alpha-2 country code, e.g. 'ZW' for Zimbabwe.
    country_code  CHAR(2) NOT NULL CHECK (country_code ~ '^[A-Z]{2}$'),

    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),

    -- id alone is already unique, so this pair is too. We declare it anyway
    -- because a foreign key can only point at columns with a UNIQUE or
    -- PRIMARY KEY constraint, and the transfers table needs to reference
    -- (id, customer_id) together. See the transfers table below.
    UNIQUE (id, customer_id)
);

-- -----------------------------------------------------------------------------
-- transfers
-- -----------------------------------------------------------------------------
CREATE TABLE transfers (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    customer_id   BIGINT NOT NULL REFERENCES customers (id),
    recipient_id  BIGINT NOT NULL,

    -- Business rules from the brief, enforced by the database as a last line
    -- of defence. The API checks them too, but if a bug or a manual SQL
    -- statement ever tries to break them, PostgreSQL refuses the row.
    amount        NUMERIC(12, 2) NOT NULL CHECK (amount BETWEEN 10 AND 1000),
    fee           NUMERIC(12, 2) NOT NULL CHECK (fee >= 2),
    total         NUMERIC(12, 2) NOT NULL,

    -- TEXT + CHECK instead of a PostgreSQL ENUM type: it does the same job,
    -- and adding a new status later is a simple constraint change.
    status        TEXT NOT NULL DEFAULT 'PENDING'
                  CHECK (status IN ('PENDING', 'PAID', 'FAILED', 'CANCELLED')),

    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),

    -- Changes when the status changes (for example when a transfer is
    -- cancelled), so we keep a record of when that happened.
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),

    -- The customer always pays the amount plus the fee.
    CONSTRAINT transfers_total_is_amount_plus_fee CHECK (total = amount + fee),

    -- Composite foreign key: the (recipient_id, customer_id) pair must exist
    -- in recipients. That means the database itself guarantees that the
    -- recipient belongs to the customer making the transfer. A plain foreign
    -- key on recipient_id alone would let customer 1 send to customer 2's
    -- recipient.
    CONSTRAINT transfers_recipient_belongs_to_customer
        FOREIGN KEY (recipient_id, customer_id)
        REFERENCES recipients (id, customer_id)
);

-- -----------------------------------------------------------------------------
-- Indexes: PostgreSQL does not index foreign keys automatically. These match
-- the ways the API and the reports read the data.
-- -----------------------------------------------------------------------------

-- GET /customers/{id}/transfers: one customer's transfers, newest first.
CREATE INDEX transfers_customer_id_created_at_idx
    ON transfers (customer_id, created_at DESC);

-- Report (a): PENDING transfers older than a given time.
CREATE INDEX transfers_status_created_at_idx
    ON transfers (status, created_at);

-- Looking up a customer's saved recipients.
CREATE INDEX recipients_customer_id_idx
    ON recipients (customer_id);
