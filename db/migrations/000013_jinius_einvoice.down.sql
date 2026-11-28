BEGIN;
ALTER TABLE invoices DROP COLUMN jinius_status, DROP COLUMN jinius_error, DROP COLUMN jinius_synced_at, DROP COLUMN exemption_reason;
DROP TRIGGER invoice_lines_default_tax_code ON invoice_lines;
DROP FUNCTION invoice_line_default_tax_code();
ALTER TABLE invoice_lines DROP CONSTRAINT invoice_lines_tax_code_rate, DROP COLUMN tax_code;
ALTER TABLE company DROP COLUMN vat_number, DROP COLUMN company_reg_number, DROP COLUMN city, DROP COLUMN postcode,
    DROP COLUMN country_code, DROP COLUMN jinius_synced_at;
ALTER TABLE counterparties DROP COLUMN vat_number, DROP COLUMN company_reg_number, DROP COLUMN address, DROP COLUMN city,
    DROP COLUMN postcode, DROP COLUMN country_code;
COMMIT;
