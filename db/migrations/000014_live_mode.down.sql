BEGIN;
DROP FUNCTION go_live();
DROP VIEW sample_invoices;
DROP TRIGGER invoices_no_mock_when_live ON invoices;
DROP FUNCTION invoices_no_mock_when_live();
ALTER TABLE company DROP COLUMN live;
COMMIT;
