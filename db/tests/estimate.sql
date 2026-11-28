-- Checks the spending estimate (migrations 000010 to 000012) on made-up bank history, independent of today's
-- date: the clock moves to the 15th of next month first. Runs in one transaction that is rolled
-- back, so the database is left exactly as it was.
--
--   psql -v ON_ERROR_STOP=1 -f db/tests/estimate.sql

\set QUIET on
\o /dev/null
BEGIN;

CREATE FUNCTION pg_temp.check(p_ok boolean, p_what text) RETURNS void
LANGUAGE plpgsql AS $$
BEGIN
    IF p_ok IS NOT TRUE THEN RAISE EXCEPTION 'CHECK FAILED: %', p_what; END IF;
    RAISE NOTICE 'ok  %', p_what;
END $$;

-- First day of the month p_months from this month.
CREATE FUNCTION pg_temp.m(p_months integer) RETURNS date
LANGUAGE sql AS $$ SELECT (date_trunc('month', kerdos_today()) + make_interval(months => p_months))::date; $$;

-- A debit of p_cents on day p_day of the month p_months from this month.
CREATE FUNCTION pg_temp.spend(p_months integer, p_day integer, p_cents bigint, p_category text) RETURNS void
LANGUAGE sql AS $$
    INSERT INTO bank_transactions (bank_account_id, boc_transaction_id, booked_date, dc_ind, amount_cents, description, category)
    SELECT id, 'test-' || gen_random_uuid(), pg_temp.m(p_months) + (p_day - 1), 'debit', -p_cents, p_category, p_category
    FROM bank_accounts WHERE is_primary;
$$;

-- Today is the 15th of next month, and the bank history and known bills are ours alone.
UPDATE company SET clock_offset_days = clock_offset_days
    + ((date_trunc('month', kerdos_today()) + interval '1 month 14 days')::date - kerdos_today());
UPDATE payments SET bank_transaction_id = NULL;
DELETE FROM bank_transactions;
UPDATE invoices SET category = NULL WHERE direction = 'payable';
UPDATE cashflows SET active = false;

-- Gate ----------------------------------------------------------------------------------------

SELECT pg_temp.check((SELECT NOT ready AND months_have = 0 AND months_needed = 6 FROM estimate_status()),
                     'no bank history: collecting, 6 months to go');

SELECT pg_temp.spend(-5, 1, 1000, 'Other');
SELECT pg_temp.check((SELECT NOT ready AND months_have = 5 AND months_needed = 1 FROM estimate_status()),
                     '5 closed months: collecting, 1 month to go');
SELECT pg_temp.check(NOT EXISTS (SELECT 1 FROM estimate_costs()) AND NOT EXISTS (SELECT 1 FROM estimate_band()),
                     'no costs and no band before the gate opens');

SELECT pg_temp.spend(-6, 2, 1000, 'Other');
SELECT pg_temp.check((SELECT NOT ready AND months_have = 5 FROM estimate_status()),
                     'history starting on the 2nd does not count that month');

DELETE FROM bank_transactions;

-- History ---------------------------------------------------------------------------------------
-- Utilities: every month on the 5th, 100 to 150, and paid this month already.
SELECT pg_temp.spend(-7 + n, 5, 10000 + (n - 1) * 1000, 'Utilities') FROM generate_series(1, 6) AS n;
SELECT pg_temp.spend(0, 5, 12000, 'Utilities');
-- Software: every month on the 10th, 59, not paid this month (today is the 15th).
SELECT pg_temp.spend(-7 + n, 10, 5900, 'Software') FROM generate_series(1, 6) AS n;
-- Rent: every month on the 1st, not paid this month.
SELECT pg_temp.spend(-7 + n, 1, 150000, 'Rent') FROM generate_series(1, 6) AS n;
-- Insurance: every 3 months on the 20th, next one due next month.
SELECT pg_temp.spend(-5, 20, 60000, 'Insurance');
SELECT pg_temp.spend(-2, 20, 62000, 'Insurance');
-- Tax: two months apart, but the one due two months ago never came: not a rhythm.
SELECT pg_temp.spend(-6, 12, 30000, 'Tax');
SELECT pg_temp.spend(-4, 12, 34000, 'Tax');
-- Supplies: a single big purchase.
SELECT pg_temp.spend(-3, 8, 120000, 'Supplies');
-- An uncategorised row counts as Other; a credit is ignored.
SELECT pg_temp.spend(-4, 3, 2500, NULL);
INSERT INTO bank_transactions (bank_account_id, boc_transaction_id, booked_date, dc_ind, amount_cents, description, category)
SELECT id, 'test-credit', pg_temp.m(-2) + 3, 'credit', 500000, 'Client', 'Income' FROM bank_accounts WHERE is_primary;

SELECT pg_temp.check((SELECT ready AND months_have = 6 AND months_needed = 0 FROM estimate_status()),
                     '6 closed months: ready');

CREATE TEMP TABLE e AS SELECT * FROM estimate_costs();

SELECT pg_temp.check(NOT EXISTS (SELECT 1 FROM e WHERE on_date <= kerdos_today() OR on_date > kerdos_today() + 90),
                     'every cost is from tomorrow to day 90');
SELECT pg_temp.check(NOT EXISTS (SELECT 1 FROM e WHERE category = 'Income'), 'money in is never predicted');

-- Monthly.
SELECT pg_temp.check((SELECT array_agg(on_date ORDER BY on_date) FROM e WHERE category = 'Utilities')
                     = ARRAY[pg_temp.m(1) + 4, pg_temp.m(2) + 4, pg_temp.m(3) + 4],
                     'utilities: the 5th of the next 3 months, this month already paid');
SELECT pg_temp.check((SELECT bool_and(rhythm = 'monthly' AND every_months = 1 AND low_cents = 10000 AND high_cents = 15000)
                      FROM e WHERE category = 'Utilities'),
                     'utilities: monthly, between the cheapest and dearest month');

-- Late, and skipped.
SELECT pg_temp.check((SELECT late AND on_date = kerdos_today() + 1 FROM e WHERE category = 'Software' ORDER BY on_date LIMIT 1),
                     'software 5 days late moves to tomorrow');
SELECT pg_temp.check((SELECT late FROM e WHERE category = 'Rent' ORDER BY on_date LIMIT 1),
                     'rent 14 days late is still late (under half a month)');

-- Every k months.
SELECT pg_temp.check((SELECT count(*) = 1 AND bool_and(rhythm = 'every_months' AND every_months = 3
                                                  AND on_date = pg_temp.m(1) + 19
                                                  AND low_cents = 60000 AND high_cents = 62000)
                      FROM e WHERE category = 'Insurance'),
                     'insurance: every 3 months, once in 90 days, between its two payments');

-- One-offs.
SELECT pg_temp.check((SELECT count(*) = 1 AND bool_and(rhythm = 'one_off' AND low_cents = 0 AND high_cents = 120000
                                                  AND on_date = kerdos_today() + 1)
                      FROM e WHERE category = 'Supplies'),
                     'a single purchase counts once, between 0 and its amount');
SELECT pg_temp.check((SELECT count(*) = 1 AND bool_and(rhythm = 'one_off' AND high_cents = 34000) FROM e WHERE category = 'Tax'),
                     'a rhythm that missed a payment is a one-off');
SELECT pg_temp.check((SELECT count(*) = 1 AND bool_and(high_cents = 2500) FROM e WHERE category = 'Other'),
                     'uncategorised spending counts as Other');

SELECT pg_temp.check(NOT EXISTS (SELECT 1 FROM e WHERE covered_by IS NOT NULL), 'nothing covered without known bills');

-- Known bills and cash flows -------------------------------------------------------------------

INSERT INTO counterparties (name, default_category) VALUES ('Test Power Co', 'Utilities');
INSERT INTO invoices (number, direction, counterparty_id, description, amount_cents, issue_date, due_date, status, source)
SELECT 'TPC-1', 'payable', id, 'Power', 11000, kerdos_today(), pg_temp.m(1) + 7, 'sent', 'manual'
FROM counterparties WHERE name = 'Test Power Co';
SELECT pg_temp.check((SELECT category = 'Utilities' FROM invoices WHERE number = 'TPC-1'),
                     'a new bill takes its supplier''s default category');

INSERT INTO cashflows (direction, label, category, amount_cents, next_date, recurrence)
VALUES ('out', 'Policy renewal', 'Insurance', 61000, pg_temp.m(1) + 24, 'once'),
       ('out', 'Licence', 'Software', 5900, kerdos_today() + 17, 'once'),
       ('out', 'Owner drawings', NULL, 50000, kerdos_today() + 3, 'once');

DROP TABLE e;
CREATE TEMP TABLE e AS SELECT * FROM estimate_costs();

SELECT pg_temp.check((SELECT covered_by = 'Test Power Co · Power' FROM e WHERE category = 'Utilities' AND on_date = pg_temp.m(1) + 4),
                     'a bill 3 days after a predicted cost covers it');
SELECT pg_temp.check((SELECT count(*) = 2 FROM e WHERE category = 'Utilities' AND covered_by IS NULL),
                     'the bill covers one month only');
SELECT pg_temp.check((SELECT covered_by = 'Policy renewal' FROM e WHERE category = 'Insurance'),
                     'a cash flow 5 days after the insurance covers it (window 45 days)');
SELECT pg_temp.check((SELECT covered_by IS NULL FROM e WHERE category = 'Software' AND late),
                     'a known item 16 days after a monthly cost does not cover it');
SELECT pg_temp.check((SELECT covered_by = 'Licence' FROM e WHERE category = 'Software' AND on_date = pg_temp.m(1) + 9),
                     '... it covers the nearer one next month instead');
SELECT pg_temp.check(NOT EXISTS (SELECT 1 FROM e WHERE covered_by = 'Owner drawings'),
                     'a known item with no category covers nothing');

-- Band ----------------------------------------------------------------------------------------

SELECT pg_temp.check((SELECT count(*) = 91 FROM estimate_band()), 'band: one row per day, today to day 90');
SELECT pg_temp.check((SELECT b.low_cents = p.balance_cents AND b.high_cents = p.balance_cents
                      FROM estimate_band() b JOIN forecast_points(90) p ON p.day = b.day WHERE b.day = 0),
                     'band starts at the hard forecast');
SELECT pg_temp.check((SELECT p.balance_cents - b.low_cents = (SELECT sum(high_cents) FROM e WHERE covered_by IS NULL)
                         AND p.balance_cents - b.high_cents = (SELECT sum(low_cents) FROM e WHERE covered_by IS NULL)
                      FROM estimate_band() b JOIN forecast_points(90) p ON p.day = b.day WHERE b.day = 90),
                     'band edges are the hard forecast minus uncovered costs at their highest and lowest');
SELECT pg_temp.check(NOT EXISTS (SELECT 1 FROM estimate_band() WHERE low_cents > high_cents), 'low edge never above high edge');

-- Two days later the unpaid rent is 16 days late: more than half a month, so it is skipped.
UPDATE company SET clock_offset_days = clock_offset_days + 2;
SELECT pg_temp.check(NOT EXISTS (SELECT 1 FROM estimate_costs() WHERE category = 'Rent' AND late),
                     'rent 16 days late is skipped');

-- History window (6, 12, 18 or 24 months) ------------------------------------------------------

DELETE FROM bank_transactions;
UPDATE invoices SET category = NULL WHERE direction = 'payable';
UPDATE cashflows SET active = false;
-- 18 months of utilities, none 20 months ago, then 3 more: 24 months of history in all.
SELECT pg_temp.spend(-n, 1, 10000, 'Utilities') FROM generate_series(1, 18) AS n;
SELECT pg_temp.spend(-n, 1, 10000, 'Utilities') FROM generate_series(21, 24) AS n;
-- Tax once a year, 11 and 23 months ago.
SELECT pg_temp.spend(-11, 20, 200000, 'Tax');
SELECT pg_temp.spend(-23, 20, 200000, 'Tax');

SELECT pg_temp.check((SELECT ready AND months_have = 24 FROM estimate_status(24)), '24 months of history: the 24-month window is ready');
SELECT pg_temp.check(NOT EXISTS (SELECT 1 FROM estimate_costs(90, 6) WHERE category = 'Tax'), '6 months: a yearly bill is not seen');
SELECT pg_temp.check((SELECT rhythm = 'one_off' FROM estimate_costs(90, 12) WHERE category = 'Tax'), '12 months: a yearly bill seen once is a one-off');
SELECT pg_temp.check((SELECT rhythm = 'every_months' AND every_months = 12 AND on_date = pg_temp.m(1) + 19
                      FROM estimate_costs(90, 24) WHERE category = 'Tax'),
                     '24 months: a yearly bill is seen twice and expected next month');
SELECT pg_temp.check((SELECT bool_and(rhythm = 'monthly') FROM estimate_costs(90, 18) WHERE category = 'Utilities'),
                     '18 months with spend every month: monthly');
SELECT pg_temp.check((SELECT bool_and(rhythm <> 'monthly') FROM estimate_costs(90, 24) WHERE category = 'Utilities'),
                     '24 months with one month missing: not monthly');
SELECT pg_temp.check((SELECT count(*) = 91 FROM estimate_band(90, 24)), 'band for the 24-month window');

-- A salary paid since 4 months ago is monthly, not a one-off, even on the 24-month window.
SELECT pg_temp.spend(-n, 28, 90000, 'Salaries') FROM generate_series(1, 4) AS n;
SELECT pg_temp.check((SELECT bool_and(rhythm = 'monthly') FROM estimate_costs(90, 24) WHERE category = 'Salaries'),
                     'a bill paid every month since it started is monthly');
-- One odd month: a 1,350 laptop among 10 bank charges.
SELECT pg_temp.spend(-n, 3, 1000, 'Other') FROM generate_series(1, 24) AS n;
SELECT pg_temp.spend(-14, 9, 135000, 'Other');
SELECT pg_temp.check((SELECT bool_and(high_cents = 1000) FROM estimate_costs(90, 24) WHERE category = 'Other'),
                     '24 months: one odd month does not set the high end');
SELECT pg_temp.spend(-3, 9, 135000, 'Other');
SELECT pg_temp.check((SELECT bool_and(high_cents = 136000) FROM estimate_costs(90, 6) WHERE category = 'Other'),
                     '6 months: the dearest month still sets the high end');

DELETE FROM bank_transactions WHERE booked_date < pg_temp.m(-12);
SELECT pg_temp.check((SELECT NOT ready AND months_have = 12 AND months_needed = 6 FROM estimate_status(18)),
                     '12 months of history: the 18-month window needs 6 more');
SELECT pg_temp.check(NOT EXISTS (SELECT 1 FROM estimate_costs(90, 18)) AND NOT EXISTS (SELECT 1 FROM estimate_band(90, 18)),
                     'no costs and no band for a window without enough history');

DO $$ BEGIN
    BEGIN
        PERFORM * FROM estimate_costs(90, 9);
        RAISE EXCEPTION 'a 9-month window was accepted';
    EXCEPTION WHEN invalid_parameter_value THEN
        RAISE NOTICE 'ok  only 6, 12, 18 or 24 months are allowed';
    END;
END $$;

\echo 'ALL ESTIMATE CHECKS PASSED'
ROLLBACK;
