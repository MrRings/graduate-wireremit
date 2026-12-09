-- =============================================================================
-- Reports for the Wiremit transfers service
-- =============================================================================

-- -----------------------------------------------------------------------------
-- (a) PENDING transfers older than 1 hour, with customer and recipient names.
--
-- These are transfers that look stuck, so the oldest are listed first.
-- -----------------------------------------------------------------------------
SELECT
    t.id                      AS transfer_id,
    c.full_name               AS customer_name,
    r.full_name               AS recipient_name,
    t.amount,
    t.fee,
    t.total,
    t.created_at,
    date_trunc('minute', now() - t.created_at) AS pending_for
FROM transfers  t
JOIN customers  c ON c.id = t.customer_id
JOIN recipients r ON r.id = t.recipient_id
WHERE t.status = 'PENDING'
  AND t.created_at < now() - interval '1 hour'
ORDER BY t.created_at;


-- -----------------------------------------------------------------------------
-- (b) Total amount and total fees per customer for this month, highest first.
--
-- Assumption: FAILED and CANCELLED transfers are left out, because no money
-- moved and no fee was earned. PENDING and PAID transfers are counted.
--
-- "This month" is written as a range on created_at
-- (from the 1st of this month, up to but not including the 1st of next month)
-- instead of something like date_trunc('month', created_at) = ..., because a
-- plain range on the column lets PostgreSQL use an index on created_at.
--
-- "Highest first" means the largest total amount; ties are broken by fees.
-- -----------------------------------------------------------------------------
SELECT
    c.id               AS customer_id,
    c.full_name        AS customer_name,
    count(*)           AS transfer_count,
    sum(t.amount)      AS total_amount,
    sum(t.fee)         AS total_fees
FROM transfers t
JOIN customers c ON c.id = t.customer_id
WHERE t.status IN ('PENDING', 'PAID')
  AND t.created_at >= date_trunc('month', now())
  AND t.created_at <  date_trunc('month', now()) + interval '1 month'
GROUP BY c.id, c.full_name
ORDER BY total_amount DESC, total_fees DESC;


-- -----------------------------------------------------------------------------
-- (c) Customers who have never sent a transfer.
--
-- NOT EXISTS reads as "customers for whom no transfer exists". It is safer
-- than NOT IN (SELECT customer_id ...), which returns no rows at all if the
-- subquery ever contains a NULL.
-- -----------------------------------------------------------------------------
SELECT
    c.id,
    c.full_name,
    c.email,
    c.created_at
FROM customers c
WHERE NOT EXISTS (
    SELECT 1
    FROM transfers t
    WHERE t.customer_id = c.id
)
ORDER BY c.id;
