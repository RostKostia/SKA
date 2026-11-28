-- Paying a supplier's invoice (a payable) from the app: the money leaves our account (a debit on
-- the bank, the sample one in the demo) and, for a Jinius invoice, Jinius is told. The payment's
-- evidence is that debit or the Jinius reference.

BEGIN;

ALTER TABLE payments DROP CONSTRAINT payments_basis_check;
ALTER TABLE payments ADD CONSTRAINT payments_basis_check
    CHECK (basis IN ('jinius_onebank', 'declared_and_accepted', 'jinius_sync', 'demo_seed', 'paid_out'));

ALTER TABLE payments DROP CONSTRAINT payments_evidence_check;
ALTER TABLE payments ADD CONSTRAINT payments_evidence_check CHECK (
    (basis = 'declared_and_accepted') = (declaration_id IS NOT NULL)
    AND (basis NOT IN ('jinius_onebank', 'jinius_sync') OR external_id IS NOT NULL)
    AND (basis <> 'paid_out' OR bank_transaction_id IS NOT NULL OR external_id IS NOT NULL));

-- Only bills we owe are paid out.
CREATE FUNCTION payments_paid_out_payable() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.basis = 'paid_out' AND NOT EXISTS (SELECT 1 FROM invoices WHERE id = NEW.invoice_id AND direction = 'payable') THEN
        RAISE EXCEPTION 'only payables are paid out' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER payments_paid_out_payable BEFORE INSERT ON payments
    FOR EACH ROW EXECUTE FUNCTION payments_paid_out_payable();

COMMIT;
