-- Back to the sample balance: going live keeps removing the sample invoices, but no longer the
-- sample bank. The mock balance is allowed again, and the sample bank (a €1,000 account, 24 months
-- of history, the demo deposit) comes back if it was removed.

BEGIN;

DROP TRIGGER balance_snapshots_no_mock_when_live ON balance_snapshots;
DROP TRIGGER bank_connections_no_mock_when_live ON bank_connections;
DROP TRIGGER bank_transactions_no_mock_when_live ON bank_transactions;
DROP FUNCTION bank_no_mock_when_live();

CREATE OR REPLACE FUNCTION go_live() RETURNS integer
LANGUAGE plpgsql AS $$
DECLARE
    v_ids uuid[];
    v_n   integer;
BEGIN
    SELECT coalesce(array_agg(id), '{}') INTO v_ids FROM sample_invoices;
    DELETE FROM payment_initiations WHERE invoice_id = ANY (v_ids);
    DELETE FROM payment_declarations WHERE invoice_id = ANY (v_ids);
    DELETE FROM payment_suggestions WHERE invoice_id = ANY (v_ids);
    DELETE FROM payments WHERE invoice_id = ANY (v_ids);
    DELETE FROM financing_offer_invoices WHERE invoice_id = ANY (v_ids);
    DELETE FROM outbound_messages WHERE invoice_id = ANY (v_ids);
    UPDATE invoices SET financed_by_offer_id = NULL WHERE id = ANY (v_ids) AND financed_by_offer_id IS NOT NULL;
    DELETE FROM invoices WHERE id = ANY (v_ids);
    GET DIAGNOSTICS v_n = ROW_COUNT;
    UPDATE company SET live = true;
    RETURN v_n;
END $$;

DROP FUNCTION purge_sample_bank();

-- The sample bank, as in db/seed/sample.sql, when it is missing (and the company exists).
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM company) OR EXISTS (SELECT 1 FROM bank_connections WHERE provider = 'mock') THEN
        RETURN;
    END IF;
    INSERT INTO bank_connections (provider, subscription_id, status, permissions, starts_on, expires_on)
    VALUES ('mock', 'sample-subscription', 'active',
            '{"accounts": {"transactionHistory": true, "balance": true, "details": true, "checkFundsAvailability": false}}',
            kerdos_today(), kerdos_today() + 180);
    INSERT INTO bank_accounts (bank_connection_id, boc_account_id, iban, account_type, name, is_primary)
    SELECT id, 'sample-account-1', 'CY00 0000 0000 0000 0000 0000 0000', 'CURRENT', 'Business current account',
           NOT EXISTS (SELECT 1 FROM bank_accounts WHERE is_primary)
    FROM bank_connections WHERE subscription_id = 'sample-subscription';
    INSERT INTO balance_snapshots (bank_account_id, available_cents, current_cents, source)
    SELECT id, 100000, 100000, 'mock' FROM bank_accounts WHERE boc_account_id = 'sample-account-1';
INSERT INTO bank_transactions (bank_account_id, boc_transaction_id, booked_date, dc_ind, amount_cents,
                               description, category)
SELECT (SELECT id FROM bank_accounts WHERE boc_account_id = 'sample-account-1'),
       'sample-' || r.n || '-' || r.category || '-' || r.day,
       r.m + (least(r.day, extract(day FROM r.m + interval '1 month' - interval '1 day')::integer) - 1),
       CASE WHEN r.amount < 0 THEN 'debit' ELSE 'credit' END,
       r.amount, r.description, r.category
FROM (
    SELECT mo.n, mo.m, t.*
    FROM (SELECT g.n, (date_trunc('month', kerdos_today()) - make_interval(months => g.n))::date AS m
          FROM generate_series(0, 24) AS g(n)) mo
    CROSS JOIN LATERAL (SELECT extract(month FROM mo.m)::integer AS mon) c
    CROSS JOIN LATERAL (VALUES
        -- Rent went up a year ago.
        ('Rent',       1, -CASE WHEN mo.n > 12 THEN 140000 ELSE 150000 END,                 'Studio rent',                 true),
        -- Electricity peaks with summer air conditioning, and a little in winter.
        ('Utilities',  6, -(7000 + CASE WHEN c.mon IN (7, 8) THEN 9000 WHEN c.mon IN (6, 9) THEN 5000
                                        WHEN c.mon IN (1, 2) THEN 4000 WHEN c.mon IN (3, 12) THEN 2000 ELSE 0 END
                                 + (mo.n * 1300) % 1500),                                   'EAC electricity',             true),
        ('Utilities', 12, -CASE WHEN mo.n <= 8 THEN 4900 ELSE 4500 END,                      'Internet',                    true),
        ('Software',  10, -5900,                                                             'Design software',             true),
        ('Software',   3, -2500,                                                             'Accounting software',         mo.n <= 9),
        -- Materials two or three times a month, more printing in the busy seasons.
        ('Supplies',   4 + mo.n % 5,  -(4000 + (mo.n * 3700) % 6000),                        'Materials',                   true),
        ('Supplies',  17 + mo.n % 6,  -(3000 + (mo.n * 2900) % 9000),                        'Materials',                   mo.n % 4 <> 1),
        ('Supplies',  24, -(12000 + (mo.n * 1100) % 5000),                                   'Printing',                    c.mon IN (3, 4, 9, 10, 11)),
        -- A part-time assistant since 15 months ago; the 13th salary is paid in December.
        ('Salaries',  28, -CASE WHEN c.mon = 12 THEN 180000 ELSE 90000 END,                  'Assistant salary',            mo.n <= 15),
        ('Other',     27, -(450 + (mo.n * 170) % 500),                                       'Bank charges',                true),
        ('Other',     14, -(8000 + (mo.n * 2300) % 12000),                                   'Facebook ads',                mo.n IN (2, 5, 6, 9, 13, 17, 20)),
        ('Other',      9, -135000,                                                           'New laptop',                  mo.n = 14),
        ('Insurance', 20, -CASE WHEN mo.n > 12 THEN 57000 ELSE 60000 END,                    'Business insurance',          mo.n > 0 AND mo.n % 3 = 0),
        ('Tax',       20, -CASE mo.n WHEN 11 THEN 200000 ELSE 185000 END,                    'Provisional tax',             mo.n IN (11, 23)),
        -- Money in: client payments, quieter in winter, busier in spring and autumn.
        ('Income',    12,  60000 + (mo.n * 4100) % 30000,                                    'Client payments',             true),
        ('Income',    25,  CASE WHEN c.mon IN (12, 1, 2) THEN 50000 WHEN c.mon IN (3, 4, 9, 10, 11) THEN 140000 ELSE 95000 END
                           + (mo.n * 2700) % 20000,                                          'Client payments',             true)
    ) AS t(category, day, amount, description, active)
    WHERE t.active
) r
WHERE r.n > 0 OR r.day < extract(day FROM kerdos_today());
    IF NOT EXISTS (SELECT 1 FROM cashflows WHERE source = 'demo') THEN
        INSERT INTO cashflows (direction, label, category, amount_cents, next_date, recurrence, source)
        VALUES ('in', 'Maria Savva, deposit', 'Income', 30000, kerdos_today() + 2, 'once', 'demo');
    END IF;
END $$;

COMMIT;
