-- Jinius e-invoicing (Kerdos → Jinius): the taxation fields Jinius needs for both parties, a VAT
-- category per invoice line, and where each invoice stands on Jinius.

BEGIN;

-- The client as a Jinius legal entity. Jinius needs at least two of VAT number, tax id (TIC, the
-- existing tax_id column) and company registration number, and they must match its records.
ALTER TABLE counterparties
    ADD COLUMN vat_number         text,
    ADD COLUMN company_reg_number text,
    ADD COLUMN address            text,
    ADD COLUMN city               text,
    ADD COLUMN postcode           text,
    ADD COLUMN country_code       char(2) DEFAULT 'CY';

-- Our own company, as Jinius knows it (filled from the Jinius API; tax_id, legal_name and address
-- already exist).
ALTER TABLE company
    ADD COLUMN vat_number         text,
    ADD COLUMN company_reg_number text,
    ADD COLUMN city               text,
    ADD COLUMN postcode           text,
    ADD COLUMN country_code       char(2) DEFAULT 'CY',
    ADD COLUMN jinius_synced_at   timestamptz;

-- The VAT category of each line, as Jinius names it. vat_rate_percent stays the rate the database
-- computes VAT with; the category tells 0% apart from exempt, reverse charge, export and so on.
ALTER TABLE invoice_lines
    ADD COLUMN tax_code text CHECK (tax_code IN ('NineteenPercent', 'NinePercent', 'FivePercent', 'ThreePercent',
        'None', 'Exempted', 'ReverseCharge', 'ExportItem', 'EeaIntraCommunity', 'OutsideVatScope')),
    ADD CONSTRAINT invoice_lines_tax_code_rate CHECK (
        tax_code IS NULL
        OR (tax_code = 'NineteenPercent' AND vat_rate_percent = 19)
        OR (tax_code = 'NinePercent'     AND vat_rate_percent = 9)
        OR (tax_code = 'FivePercent'     AND vat_rate_percent = 5)
        OR (tax_code = 'ThreePercent'    AND vat_rate_percent = 3)
        OR (tax_code IN ('None', 'Exempted', 'ReverseCharge', 'ExportItem', 'EeaIntraCommunity', 'OutsideVatScope')
            AND vat_rate_percent = 0));

UPDATE invoice_lines SET tax_code = CASE vat_rate_percent
    WHEN 19 THEN 'NineteenPercent' WHEN 9 THEN 'NinePercent' WHEN 5 THEN 'FivePercent' WHEN 3 THEN 'ThreePercent'
    WHEN 0 THEN 'None' END
WHERE tax_code IS NULL;

-- A line written without a category gets the plain one for its rate (0% is 'None', not exempt).
CREATE FUNCTION invoice_line_default_tax_code() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.tax_code IS NULL THEN
        NEW.tax_code := CASE NEW.vat_rate_percent
            WHEN 19 THEN 'NineteenPercent' WHEN 9 THEN 'NinePercent' WHEN 5 THEN 'FivePercent'
            WHEN 3 THEN 'ThreePercent' WHEN 0 THEN 'None' END;
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER invoice_lines_default_tax_code BEFORE INSERT OR UPDATE OF vat_rate_percent, tax_code ON invoice_lines
    FOR EACH ROW EXECUTE FUNCTION invoice_line_default_tax_code();

-- Where the invoice stands on Jinius. jinius_status is Jinius's own status (WaitingApproval,
-- Approved, Paid, Rejected, Voided, InReview) or 'email_only' when the client isn't on Jinius and
-- the invoice went out by email alone; jinius_error is the last thing that went wrong.
ALTER TABLE invoices
    ADD COLUMN jinius_status    text,
    ADD COLUMN jinius_error     text,
    ADD COLUMN jinius_synced_at timestamptz,
    ADD COLUMN exemption_reason text;

COMMIT;
