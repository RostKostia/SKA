-- Live mode: the company works with the real Jinius. Going live removes the sample (mock) invoices
-- and, from then on, the database refuses mock invoices and the demo reset is off.

BEGIN;

ALTER TABLE company ADD COLUMN live boolean NOT NULL DEFAULT false;

-- No invoice delivered by the mock once live.
CREATE FUNCTION invoices_no_mock_when_live() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.provider = 'mock' AND coalesce((SELECT live FROM company), false) THEN
        RAISE EXCEPTION 'Kerdos is live: invoices go through Jinius, never the mock' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER invoices_no_mock_when_live BEFORE INSERT OR UPDATE OF provider ON invoices
    FOR EACH ROW EXECUTE FUNCTION invoices_no_mock_when_live();

-- Sample invoices: delivered by the mock, paid in the sample data, or the sample's bills (payables
-- typed by hand, not imported from Jinius or a file).
CREATE VIEW sample_invoices AS
SELECT i.id FROM invoices i
WHERE i.provider = 'mock'
   OR (i.direction = 'payable' AND i.provider IS NULL AND i.source = 'manual')
   OR EXISTS (SELECT 1 FROM payments p WHERE p.invoice_id = i.id AND p.basis = 'demo_seed');

-- Removes the sample invoices with everything hanging on them, then turns live mode on. Returns
-- how many invoices it removed. Numbers already used are never given again.
CREATE FUNCTION go_live() RETURNS integer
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

COMMIT;
