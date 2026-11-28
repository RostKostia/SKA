DROP TRIGGER invoices_paid_guard ON invoices;
DROP FUNCTION invoices_paid_guard();
DROP TRIGGER payments_guard ON payments;
DROP FUNCTION payments_guard();
ALTER TABLE payment_initiations DROP CONSTRAINT payment_initiations_provider_check;
ALTER TABLE payment_initiations ADD CONSTRAINT payment_initiations_provider_check CHECK (provider IN ('boc', 'mock'));
ALTER TABLE payments DROP CONSTRAINT payments_method_check;
UPDATE payments SET method = 'other' WHERE method IN ('declared', 'jinius');
ALTER TABLE payments ADD CONSTRAINT payments_method_check
    CHECK (method IN ('payment_link', 'pay_by_bank', 'bank_transfer', 'cash', 'other'));
ALTER TABLE payments DROP CONSTRAINT payments_evidence_check;
ALTER TABLE payments DROP CONSTRAINT payments_basis_check;
ALTER TABLE payments DROP COLUMN declaration_id, DROP COLUMN basis;
DROP TABLE payment_suggestions;
DROP TABLE payment_declarations;
