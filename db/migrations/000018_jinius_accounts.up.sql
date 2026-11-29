-- Several Jinius accounts (legal entities) can be used with one Kerdos: each Jinius invoice is
-- tagged with the account (its client id) that issued or imported it, and the app shows the active
-- account's invoices only. The same Jinius document can then be one account's receivable and
-- another's payable.

BEGIN;

ALTER TABLE invoices ADD COLUMN jinius_account text;
CREATE INDEX invoices_jinius_account_idx ON invoices (jinius_account);
COMMENT ON COLUMN invoices.jinius_account IS 'Client id of the Jinius account the invoice belongs to; NULL: local, shown for every account';

-- Which account the company details were last loaded from.
ALTER TABLE company ADD COLUMN jinius_account text;

-- A Jinius document id is unique per account, not overall.
DROP INDEX invoices_external_id_key;
CREATE UNIQUE INDEX invoices_external_id_key ON invoices (provider, external_id, coalesce(jinius_account, ''))
    WHERE external_id IS NOT NULL AND provider IS NOT NULL;

-- A payment's reference is unique per invoice (two accounts may book the same Jinius payment).
DROP INDEX payments_external_id_key;
CREATE UNIQUE INDEX payments_external_id_key ON payments (provider, external_id, invoice_id)
    WHERE external_id IS NOT NULL AND provider IS NOT NULL;

COMMIT;
