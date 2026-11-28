BEGIN;
DROP TRIGGER payments_paid_out_payable ON payments;
DROP FUNCTION payments_paid_out_payable();
ALTER TABLE payments DROP CONSTRAINT payments_evidence_check;
ALTER TABLE payments ADD CONSTRAINT payments_evidence_check CHECK (
    (basis = 'declared_and_accepted') = (declaration_id IS NOT NULL)
    AND (basis NOT IN ('jinius_onebank', 'jinius_sync') OR external_id IS NOT NULL));
ALTER TABLE payments DROP CONSTRAINT payments_basis_check;
ALTER TABLE payments ADD CONSTRAINT payments_basis_check
    CHECK (basis IN ('jinius_onebank', 'declared_and_accepted', 'jinius_sync', 'demo_seed'));
COMMIT;
