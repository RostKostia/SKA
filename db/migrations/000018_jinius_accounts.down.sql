BEGIN;
DROP INDEX payments_external_id_key;
CREATE UNIQUE INDEX payments_external_id_key ON payments (provider, external_id) WHERE external_id IS NOT NULL AND provider IS NOT NULL;
DROP INDEX invoices_external_id_key;
CREATE UNIQUE INDEX invoices_external_id_key ON invoices (provider, external_id) WHERE external_id IS NOT NULL AND provider IS NOT NULL;
ALTER TABLE company DROP COLUMN jinius_account;
DROP INDEX invoices_jinius_account_idx;
ALTER TABLE invoices DROP COLUMN jinius_account;
COMMIT;
