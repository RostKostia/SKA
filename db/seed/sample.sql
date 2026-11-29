-- Sample data for development and the demo, dated relative to the business's today
-- (kerdos_today()). Run once on a fresh database:
--   psql -v ON_ERROR_STOP=1 --single-transaction -f sample.sql
-- A second run fails on the company row and changes nothing.
--
-- The demo story this sets up (day 0 = today):
--   balance €1,000; +€300 deposit on day 2; rent −€1,500 on day 4; insurance −€600 on day 12.
--   Elena (pays ~45 days late) owes €450 due day 4, expected day 49: outside the 30-day window.
--   Andreas (pays ~30 days late) owes €380, due day −5 (overdue), expected day 25.
--   → "In 12 days you'll be €800 negative." See db/tests/demo_story.sql for the full walk-through.

-- The sample payments are the one thing allowed to have basis 'demo_seed' (see migration 6).
-- SET LOCAL lasts only for this transaction.
SET LOCAL kerdos.demo_seed = 'on';

INSERT INTO company (name, email, iban, vat_registered, payment_terms_days)
VALUES ('Nicosia Studio', 'owner@example.com', 'CY00 0000 0000 0000 0000 0000 0000', false, 14);

-- A placeholder owner with no way to sign in yet. With KERDOS_AUTH=accounts the first account
-- created takes over this row. Demo reset keeps accounts, so this only runs on an empty table.
INSERT INTO users (email, name, role)
SELECT 'owner@example.com', 'Studio Owner', 'admin'
WHERE NOT EXISTS (SELECT 1 FROM users);

-- Reminders: first overdue reminder 3 days after the due date, then every 3 days,
-- polite → firm → final. No nudges before the due date in the demo (add e.g. '{3}' for one).
INSERT INTO reminder_policies (name, is_default, before_due_days, first_after_due_days, every_days)
VALUES ('Default', true, '{}', 3, 3);

INSERT INTO message_templates (kind, tone, subject, body) VALUES
    ('invoice', NULL, 'Invoice {invoice_number} from {company_name}',
     'Hi {client_name}, here is invoice {invoice_number} for {amount}, due on {due_date}. You can pay in one tap: {payment_link}'),
    ('upcoming', NULL, 'Payment reminder: invoice {invoice_number} due on {due_date}',
     'Dear {client_name},

This is a courtesy reminder that invoice {invoice_number} is due for payment on {due_date}.

Invoice: {invoice_number}
Amount due: {amount}
Due date: {due_date}

If you have already arranged payment, please disregard this message.'),
    ('overdue', 'polite', 'Payment reminder: invoice {invoice_number} is overdue',
     'Dear {client_name},

Our records show that invoice {invoice_number} has not yet been paid and is now past its due date.

Invoice: {invoice_number}
Amount due: {amount}
Due date: {due_date}
Days overdue: {days_overdue}

If you have already made this payment, thank you, and please disregard this message. Otherwise, we would be grateful if you could arrange payment at your earliest convenience.'),
    ('overdue', 'firm', 'Overdue invoice {invoice_number}: payment required',
     'Dear {client_name},

Invoice {invoice_number} remains unpaid despite our earlier reminder. Please arrange payment in full today, or reply to this email to let us know when we can expect it.

Invoice: {invoice_number}
Amount due: {amount}
Due date: {due_date}
Days overdue: {days_overdue}

If there is a problem with the invoice, please tell us so that we can resolve it.'),
    ('overdue', 'final', 'Final notice: invoice {invoice_number}',
     'Dear {client_name},

This is our final reminder about invoice {invoice_number}, which remains unpaid after repeated reminders. Please settle the amount due today.

Invoice: {invoice_number}
Amount due: {amount}
Due date: {due_date}
Days overdue: {days_overdue}

If you are unable to pay in full, reply to this email today so that we can agree a payment plan. If we do not hear from you, we will have to consider further steps to recover the amount.'),
    ('receipt', NULL, 'Payment received for invoice {invoice_number}',
     'Hi {client_name}, thank you. We received {amount} for invoice {invoice_number}.'),
    ('owner_summary', NULL, 'Who owes you money',
     '{summary}'),
    ('budget', NULL, 'Budget warning: {category}',
     'Forecast spend for {category} is {forecast}, against a budget of {budget}.');

-- Kostas is the client invoiced live in the demo. His email should be the second phone's
-- address: UPDATE counterparties SET email = '<demo phone email>' WHERE name LIKE 'Kostas%';
INSERT INTO counterparties (name, aliases, email) VALUES
    ('Elena''s Bakery',   '{Elena,"Elena''s Bakery"}', 'elena@example.com'),
    ('Andreas Electric',  '{Andreas,"Andreas Electric"}', 'andreas@example.com'),
    ('Cyprus Tiles Ltd',  '{"Cyprus Tiles"}', 'accounts@example.com'),
    ('Kostas Hadjis',     '{Kostas,Κώστας}', 'kostas@example.com'),
    ('Studio Landlord',   '{Landlord}', 'landlord@example.com'),
    ('Cyprus Insurance',  '{}', 'billing@example.com');

-- Receivables, numbered in issue order. The first three are paid history; their payment dates
-- give each client's usual delay (Elena 45 days late, Andreas 30 late, Cyprus Tiles 2 days early).
DO $$
DECLARE
    d0 date := kerdos_today();
    r  record;
    v_id uuid;
BEGIN
    FOR r IN
        SELECT * FROM (VALUES
            ('Elena''s Bakery',   'Bread labels',         30000, -120, -106, -61),
            ('Andreas Electric',  'Logo design',          25000,  -90,  -76, -46),
            ('Cyprus Tiles Ltd',  'Brand refresh',        60000,  -20,   -6,  -8),
            ('Andreas Electric',  'Website update',       38000,  -19,   -5, NULL),
            ('Elena''s Bakery',   'Menu and logo design', 45000,  -10,    4, NULL)
        ) AS v(client, descr, amount, issue, due, paid)
        ORDER BY issue
    LOOP
        INSERT INTO invoices (number, direction, counterparty_id, description, amount_cents, vat_cents,
                              issue_date, due_date, status, source, provider, external_id, sent_at,
                              payment_link_url)
        SELECT next_invoice_number(extract(year FROM d0 + r.issue)::smallint), 'receivable', c.id,
               r.descr, r.amount, 0, d0 + r.issue, d0 + r.due, 'sent', 'manual', 'mock',
               NULL, (d0 + r.issue)::timestamptz + interval '10 hours', NULL
        FROM counterparties c WHERE c.name = r.client
        RETURNING id INTO v_id;

        UPDATE invoices SET external_id = 'mock-' || id, payment_link_url = '/pay/' || pay_token WHERE id = v_id;

        INSERT INTO invoice_lines (invoice_id, position, description, quantity, unit, unit_price_cents)
        VALUES (v_id, 1, r.descr, 1, 'service', r.amount);

        INSERT INTO outbound_messages (kind, mode, invoice_id, recipient, subject, body, status,
                                       business_date, scheduled_for, sent_at, provider, dedupe_key)
        SELECT 'invoice', 'automated', v_id, c.email,
               'Invoice ' || i.number || ' from Nicosia Studio',
               'Hi ' || c.name || ', here is invoice ' || i.number || ' for €' || (r.amount / 100) || '.',
               'sent', i.issue_date, i.sent_at, i.sent_at, 'mock', 'invoice:' || v_id || ':sent'
        FROM invoices i JOIN counterparties c ON c.id = i.counterparty_id WHERE i.id = v_id;

        IF r.paid IS NOT NULL THEN
            INSERT INTO payments (invoice_id, amount_cents, received_on, method, provider, external_id, basis)
            VALUES (v_id, r.amount, d0 + r.paid, 'bank_transfer', 'mock', 'mock-pay-' || v_id, 'demo_seed');
            -- The payment trigger marks the invoice paid at now(); show the business date instead.
            UPDATE invoices SET paid_at = (d0 + r.paid)::timestamptz + interval '12 hours' WHERE id = v_id;
        END IF;
    END LOOP;
END $$;

-- Andreas's open invoice is overdue: reminder 1 (polite) went out on day −2, so reminder 2 is due on day 1.
INSERT INTO outbound_messages (kind, mode, invoice_id, sequence, tone, policy_id, recipient, subject, body,
                               status, business_date, scheduled_for, sent_at, provider, dedupe_key)
SELECT 'overdue', 'automated', i.id, 1, 'polite', p.id, c.email,
       'Reminder: invoice ' || i.number,
       'Hi ' || c.name || ', a friendly reminder that invoice ' || i.number || ' for €380 is still open.',
       'sent', kerdos_today() - 2, now() - interval '2 days', now() - interval '2 days', 'mock',
       'invoice:' || i.id || ':overdue:1'
FROM invoices i
JOIN counterparties c ON c.id = i.counterparty_id
CROSS JOIN reminder_policies p
WHERE c.name = 'Andreas Electric' AND i.status = 'sent' AND p.is_default;

-- Spending categories of the suppliers, so their bills replace the estimate's predicted rent and insurance.
UPDATE counterparties SET default_category = 'Rent' WHERE name = 'Studio Landlord';
UPDATE counterparties SET default_category = 'Insurance' WHERE name = 'Cyprus Insurance';

-- Payables: bills the company owes.
INSERT INTO invoices (number, direction, counterparty_id, description, amount_cents, vat_cents,
                      issue_date, due_date, status, source, external_id)
SELECT v.number, 'payable', c.id, v.descr, v.amount, 0,
       kerdos_today() + v.issue, kerdos_today() + v.due, 'sent', 'manual', NULL
FROM (VALUES
    ('Studio Landlord',  'RENT-' || to_char(kerdos_today() + 4, 'YYYY-MM'), 'Studio rent', 150000, -26,  4),
    ('Cyprus Insurance', 'INS-88213',                                       'Insurance',    60000, -18, 12)
) AS v(supplier, number, descr, amount, issue, due)
JOIN counterparties c ON c.name = v.supplier;

-- Other known money: a client's deposit arriving on day 2.
INSERT INTO cashflows (direction, label, category, amount_cents, next_date, recurrence, source)
VALUES ('in', 'Maria Savva, deposit', 'Income', 30000, kerdos_today() + 2, 'once', 'demo');

-- Bank: a mock BoC connection with one primary account holding €1,000.
INSERT INTO bank_connections (provider, subscription_id, status, permissions, starts_on, expires_on)
VALUES ('mock', 'sample-subscription', 'active',
        '{"accounts": {"transactionHistory": true, "balance": true, "details": true, "checkFundsAvailability": false}}',
        kerdos_today(), kerdos_today() + 180);

INSERT INTO bank_accounts (bank_connection_id, boc_account_id, iban, account_type, name, is_primary)
SELECT id, 'sample-account-1', 'CY00 0000 0000 0000 0000 0000 0000', 'CURRENT', 'Business current account', true
FROM bank_connections WHERE subscription_id = 'sample-subscription';

INSERT INTO balance_snapshots (bank_account_id, available_cents, current_cents, source)
SELECT id, 100000, 100000, 'mock' FROM bank_accounts WHERE boc_account_id = 'sample-account-1';

-- 24 months of bank history, made to look like a real studio's account: seasons (summer air
-- conditioning, busy spring and autumn, a quiet winter), price changes (rent and internet went up),
-- a part-time assistant hired 15 months ago with a 13th salary each December, several purchases a
-- month, ads in some months, and one-offs (a laptop, yearly tax). The spending estimate learns from
-- the last 6, 12, 18 or 24 months of it. Everything is fixed arithmetic on the month, so tests can
-- rely on it.
--
-- This month (n = 0) holds only what has already happened: rows whose day is before today. There is
-- no insurance this month, so the estimate shows it as late and the open INS-88213 bill covers it.
-- Provisional tax was paid 11 and 23 months ago: the 24-month window expects it next month, 12 and
-- 18 months count it once, 6 months does not see it.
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

INSERT INTO budgets (month, category, amount_cents)
SELECT date_trunc('month', kerdos_today() + interval '1 month')::date, category, amount
FROM (VALUES ('Rent', 150000), ('Utilities', 12000), ('Software', 8000),
             ('Supplies', 15000), ('Insurance', 20000)) AS b(category, amount);

INSERT INTO chat_messages (role, text)
VALUES ('assistant', 'Good morning. Tell me who to invoice and I''ll send it through Jinius with a payment link.');
