-- The next invoice number skips numbers already in use. Invoices imported from Jinius or written by
-- hand can hold numbers the counter hasn't reached yet, and handing one of those out again fails the
-- unique number rule, so creating an invoice errors.

BEGIN;

CREATE OR REPLACE FUNCTION next_invoice_number(p_year smallint) RETURNS text
LANGUAGE plpgsql AS $$
DECLARE
    v_prefix text;
    v_n      integer;
    v_number text;
BEGIN
    SELECT invoice_prefix INTO v_prefix FROM company;
    LOOP
        INSERT INTO invoice_counters (year, last_value) VALUES (p_year, 1)
        ON CONFLICT (year) DO UPDATE SET last_value = invoice_counters.last_value + 1
        RETURNING last_value INTO v_n;
        v_number := v_prefix || '-' || p_year || '-' || lpad(v_n::text, 4, '0');
        EXIT WHEN NOT EXISTS (SELECT 1 FROM invoices WHERE direction = 'receivable' AND number = v_number);
    END LOOP;
    RETURN v_number;
END $$;

COMMIT;
