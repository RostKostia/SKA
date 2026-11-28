BEGIN;

DROP FUNCTION IF EXISTS estimate_band(integer);
DROP FUNCTION IF EXISTS estimate_costs(integer);
DROP FUNCTION IF EXISTS estimate_status();
DROP TRIGGER IF EXISTS invoices_default_category ON invoices;
DROP FUNCTION IF EXISTS invoices_default_category();
ALTER TABLE counterparties DROP COLUMN IF EXISTS default_category;
ALTER TABLE invoices DROP COLUMN IF EXISTS category;
DROP FUNCTION IF EXISTS kerdos_spend_categories();

COMMIT;
