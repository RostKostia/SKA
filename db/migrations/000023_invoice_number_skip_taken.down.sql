BEGIN;

CREATE OR REPLACE FUNCTION next_invoice_number(p_year smallint) RETURNS text
LANGUAGE sql AS $$
    WITH n AS (
        INSERT INTO invoice_counters (year, last_value) VALUES (p_year, 1)
        ON CONFLICT (year) DO UPDATE SET last_value = invoice_counters.last_value + 1
        RETURNING last_value
    )
    SELECT c.invoice_prefix || '-' || p_year || '-' || lpad(n.last_value::text, 4, '0')
    FROM n, company c;
$$;

COMMIT;
