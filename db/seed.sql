-- =============================================================================
-- Sample data (made up, no real customer data)
--
-- 4 customers, 5 recipients and 12 transfers with a mix of statuses and dates.
--
-- Dates are written relative to now() (for example now() - interval '3 hours')
-- instead of fixed dates, so the reports in queries.sql show useful results
-- whenever the database is created. The transfers dated "this month" are all
-- within the last day, so they stay in the current month except when the
-- database is created on the first day of a month.
--
-- Every fee follows the rule: 3% of the amount, minimum USD 2.00.
-- Every total is amount + fee.
-- =============================================================================

-- We insert explicit ids so the rows below can refer to each other clearly.
-- OVERRIDING SYSTEM VALUE is needed because the id columns are
-- GENERATED ALWAYS AS IDENTITY.
INSERT INTO customers (id, full_name, email) OVERRIDING SYSTEM VALUE VALUES
    (1, 'Tendai Moyo',     'tendai.moyo@example.com'),
    (2, 'Rudo Chikwanha',  'rudo.chikwanha@example.com'),
    (3, 'Farai Ncube',     'farai.ncube@example.com'),
    (4, 'Nyasha Dube',     'nyasha.dube@example.com');  -- never sends a transfer

INSERT INTO recipients (id, customer_id, full_name, phone_number, country_code) OVERRIDING SYSTEM VALUE VALUES
    (1, 1, 'Chipo Moyo',      '+263771000001', 'ZW'),
    (2, 1, 'Blessing Sibanda', '+263772000002', 'ZW'),
    (3, 2, 'Tafadzwa Chikwanha', '+263773000003', 'ZW'),
    (4, 3, 'Kudakwashe Ncube',   '+27821000004',  'ZA'),
    (5, 4, 'Simba Dube',         '+263774000005', 'ZW');

INSERT INTO transfers (id, customer_id, recipient_id, amount, fee, total, status, created_at, updated_at) OVERRIDING SYSTEM VALUE VALUES
    -- PENDING and older than 1 hour: these appear in report (a).
    (1,  1, 1,   250.00,  7.50,  257.50, 'PENDING',   now() - interval '3 hours',    now() - interval '3 hours'),
    (2,  2, 3,    10.00,  2.00,   12.00, 'PENDING',   now() - interval '5 hours',    now() - interval '5 hours'),
    -- PENDING but only 20 minutes old: NOT in report (a).
    (3,  3, 4,   100.00,  3.00,  103.00, 'PENDING',   now() - interval '20 minutes', now() - interval '20 minutes'),

    -- This month, settled.
    (4,  1, 2,  1000.00, 30.00, 1030.00, 'PAID',      now() - interval '6 hours',    now() - interval '5 hours'),
    (5,  1, 1,    66.67,  2.00,   68.67, 'PAID',      now() - interval '8 hours',    now() - interval '7 hours'),
    (6,  2, 3,   500.00, 15.00,  515.00, 'PAID',      now() - interval '10 hours',   now() - interval '9 hours'),
    (7,  3, 4,    75.00,  2.25,   77.25, 'PAID',      now() - interval '12 hours',   now() - interval '11 hours'),

    -- This month, did not go through.
    (8,  2, 3,   120.00,  3.60,  123.60, 'FAILED',    now() - interval '14 hours',   now() - interval '14 hours'),
    (9,  1, 2,   300.00,  9.00,  309.00, 'CANCELLED', now() - interval '16 hours',   now() - interval '15 hours'),

    -- Last month: should NOT count in report (b).
    (10, 1, 1,    50.00,  2.00,   52.00, 'PAID',      date_trunc('month', now()) - interval '5 days',  date_trunc('month', now()) - interval '5 days'),
    (11, 3, 4,   800.00, 24.00,  824.00, 'PAID',      date_trunc('month', now()) - interval '12 days', date_trunc('month', now()) - interval '12 days'),
    (12, 2, 3,    20.00,  2.00,   22.00, 'FAILED',    date_trunc('month', now()) - interval '20 days', date_trunc('month', now()) - interval '20 days');

-- Because we inserted explicit ids, the identity counters still start at 1.
-- Move each counter past the highest id, or the next INSERT from the API would
-- try to reuse id 1 and fail with a duplicate key error.
SELECT setval(pg_get_serial_sequence('customers',  'id'), (SELECT max(id) FROM customers));
SELECT setval(pg_get_serial_sequence('recipients', 'id'), (SELECT max(id) FROM recipients));
SELECT setval(pg_get_serial_sequence('transfers',  'id'), (SELECT max(id) FROM transfers));
