-- An invoice becomes Paid only when the other side has confirmed it. Money is never recorded as
-- received on the user's say-so alone. Every payment now says why it counts (payments.basis):
--   jinius_onebank         the payer paid through Jinius OneBank and Jinius reported the payment completed
--   declared_and_accepted  the payer declared a manual payment (markAsPaid) and the issuer accepted it
--   jinius_sync            Jinius itself reported the invoice as Paid
--   demo_seed              the sample data loaded by the demo reset (only that loader may use it)
-- Bank statement lines are only ever suggestions (payment_suggestions); they never become payments.

-- The payer says "I paid" outside Jinius OneBank; the issuer accepts or declines.
CREATE TABLE payment_declarations (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    invoice_id   uuid        NOT NULL REFERENCES invoices (id),
    amount_cents bigint      NOT NULL CHECK (amount_cents > 0),
    declared_on  date        NOT NULL DEFAULT kerdos_today(),
    note         text,
    status       text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'accepted', 'declined')),
    decided_by   uuid        REFERENCES users (id) ON DELETE SET NULL,
    decided_at   timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now(),
    CHECK ((status = 'pending') = (decided_at IS NULL))
);
CREATE UNIQUE INDEX payment_declarations_one_pending ON payment_declarations (invoice_id) WHERE status = 'pending';

-- A credit on the bank statement that looks like an open invoice's payment. Nothing more.
CREATE TABLE payment_suggestions (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    invoice_id          uuid        NOT NULL REFERENCES invoices (id),
    bank_transaction_id uuid        NOT NULL UNIQUE REFERENCES bank_transactions (id),
    amount_cents        bigint      NOT NULL CHECK (amount_cents > 0),
    status              text        NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'dismissed')),
    created_at          timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX payment_suggestions_invoice_idx ON payment_suggestions (invoice_id);

ALTER TABLE payments
    ADD COLUMN basis          text,
    ADD COLUMN declaration_id uuid UNIQUE REFERENCES payment_declarations (id);
UPDATE payments SET basis = 'demo_seed'; -- everything recorded so far is sample or mock data
ALTER TABLE payments ALTER COLUMN basis SET NOT NULL;
ALTER TABLE payments ADD CONSTRAINT payments_basis_check
    CHECK (basis IN ('jinius_onebank', 'declared_and_accepted', 'jinius_sync', 'demo_seed'));
-- The evidence has to be there: an accepted declaration, or the Jinius reference.
ALTER TABLE payments ADD CONSTRAINT payments_evidence_check CHECK (
    (basis = 'declared_and_accepted') = (declaration_id IS NOT NULL)
    AND (basis NOT IN ('jinius_onebank', 'jinius_sync') OR external_id IS NOT NULL));

-- 'cash' and 'other' were manual ways to record money nobody had confirmed.
ALTER TABLE payments DROP CONSTRAINT payments_method_check;
ALTER TABLE payments ADD CONSTRAINT payments_method_check
    CHECK (method IN ('payment_link', 'pay_by_bank', 'bank_transfer', 'declared', 'jinius'));

ALTER TABLE payment_initiations DROP CONSTRAINT payment_initiations_provider_check;
ALTER TABLE payment_initiations ADD CONSTRAINT payment_initiations_provider_check CHECK (provider IN ('jinius', 'boc', 'mock'));

CREATE FUNCTION payments_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF (NEW.invoice_id, NEW.amount_cents, NEW.basis, NEW.declaration_id) IS DISTINCT FROM
           (OLD.invoice_id, OLD.amount_cents, OLD.basis, OLD.declaration_id) THEN
            RAISE EXCEPTION 'a recorded payment cannot be changed' USING ERRCODE = 'check_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF NEW.basis = 'demo_seed' AND coalesce(current_setting('kerdos.demo_seed', true), '') <> 'on' THEN
        RAISE EXCEPTION 'payments.basis demo_seed is only for the demo seed' USING ERRCODE = 'check_violation';
    END IF;
    IF NEW.basis = 'declared_and_accepted' AND NOT EXISTS (
        SELECT 1 FROM payment_declarations d
        WHERE d.id = NEW.declaration_id AND d.invoice_id = NEW.invoice_id AND d.status = 'accepted') THEN
        RAISE EXCEPTION 'an accepted declaration for this invoice is required' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER payments_guard BEFORE INSERT OR UPDATE ON payments FOR EACH ROW EXECUTE FUNCTION payments_guard();

-- No UPDATE can mark an invoice paid unless payments already cover it (the payment trigger does it).
CREATE FUNCTION invoices_paid_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.status = 'paid' AND OLD.status IS DISTINCT FROM 'paid'
       AND coalesce((SELECT sum(amount_cents) FROM payments WHERE invoice_id = NEW.id), 0) < NEW.amount_cents THEN
        RAISE EXCEPTION 'an invoice becomes paid only through recorded payments' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER invoices_paid_guard BEFORE UPDATE ON invoices FOR EACH ROW EXECUTE FUNCTION invoices_paid_guard();
