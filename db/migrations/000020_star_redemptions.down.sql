BEGIN;
DROP TRIGGER payments_star_discount_guard ON payments;
DROP FUNCTION payments_star_discount_guard();
DELETE FROM payments WHERE basis = 'star_discount';

ALTER TABLE payments DROP CONSTRAINT payments_evidence_check;
ALTER TABLE payments ADD CONSTRAINT payments_evidence_check CHECK (
    (basis = 'declared_and_accepted') = (declaration_id IS NOT NULL)
    AND (basis NOT IN ('jinius_onebank', 'jinius_sync') OR external_id IS NOT NULL)
    AND (basis <> 'paid_out' OR bank_transaction_id IS NOT NULL OR external_id IS NOT NULL));
ALTER TABLE payments DROP CONSTRAINT payments_method_check;
ALTER TABLE payments ADD CONSTRAINT payments_method_check
    CHECK (method IN ('payment_link', 'pay_by_bank', 'bank_transfer', 'declared', 'jinius'));
ALTER TABLE payments DROP CONSTRAINT payments_basis_check;
ALTER TABLE payments ADD CONSTRAINT payments_basis_check
    CHECK (basis IN ('jinius_onebank', 'declared_and_accepted', 'jinius_sync', 'demo_seed', 'paid_out'));
ALTER TABLE payments DROP COLUMN star_redemption_id;

DROP TABLE star_redemptions;
COMMIT;
