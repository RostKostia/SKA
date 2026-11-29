-- Spending stars: 100 of them buy a 2% discount on the next bill the user pays, or all of them can
-- be moved to the Jinius marketplace. Each spend is a row in the star ledger plus a redemption here.

BEGIN;

CREATE TABLE star_redemptions (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid        NOT NULL REFERENCES users (id),
    kind        text        NOT NULL CHECK (kind IN ('discount', 'transfer')),
    stars       integer     NOT NULL CHECK (stars > 0),
    percent     integer     CHECK (percent BETWEEN 1 AND 100), -- a discount's size
    status      text        NOT NULL CHECK (status IN ('available', 'used', 'requested')),
    invoice_id  uuid        REFERENCES invoices (id),          -- the bill a discount was used on
    ledger_id   uuid        NOT NULL UNIQUE REFERENCES star_ledger (id),
    created_at  timestamptz NOT NULL DEFAULT now(),
    used_at     timestamptz,
    CHECK ((kind = 'discount') = (percent IS NOT NULL)),
    CHECK ((kind = 'discount' AND status IN ('available', 'used')) OR (kind = 'transfer' AND status = 'requested')),
    CHECK ((status = 'used') = (invoice_id IS NOT NULL AND used_at IS NOT NULL))
);
CREATE INDEX star_redemptions_user_idx ON star_redemptions (user_id, status, created_at);

-- A used discount is booked on the bill as a payment of its own, so the bill is paid in full by the
-- cash that left the account plus the discount.
ALTER TABLE payments ADD COLUMN star_redemption_id uuid UNIQUE REFERENCES star_redemptions (id);

ALTER TABLE payments DROP CONSTRAINT payments_basis_check;
ALTER TABLE payments ADD CONSTRAINT payments_basis_check
    CHECK (basis IN ('jinius_onebank', 'declared_and_accepted', 'jinius_sync', 'demo_seed', 'paid_out', 'star_discount'));

ALTER TABLE payments DROP CONSTRAINT payments_method_check;
ALTER TABLE payments ADD CONSTRAINT payments_method_check
    CHECK (method IN ('payment_link', 'pay_by_bank', 'bank_transfer', 'declared', 'jinius', 'stars'));

ALTER TABLE payments DROP CONSTRAINT payments_evidence_check;
ALTER TABLE payments ADD CONSTRAINT payments_evidence_check CHECK (
    (basis = 'declared_and_accepted') = (declaration_id IS NOT NULL)
    AND (basis NOT IN ('jinius_onebank', 'jinius_sync') OR external_id IS NOT NULL)
    AND (basis <> 'paid_out' OR bank_transaction_id IS NOT NULL OR external_id IS NOT NULL)
    AND (basis = 'star_discount') = (star_redemption_id IS NOT NULL));

-- A star discount is only for a bill, comes from a discount already used on that bill, and is at
-- most its percent of the bill.
CREATE FUNCTION payments_star_discount_guard() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.basis = 'star_discount' AND NOT EXISTS (
        SELECT 1 FROM star_redemptions r JOIN invoices i ON i.id = NEW.invoice_id
        WHERE r.id = NEW.star_redemption_id AND r.kind = 'discount' AND r.status = 'used' AND r.invoice_id = NEW.invoice_id
          AND i.direction = 'payable' AND NEW.amount_cents <= i.amount_cents * r.percent / 100) THEN
        RAISE EXCEPTION 'a star discount needs a used discount for this bill' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER payments_star_discount_guard BEFORE INSERT ON payments
    FOR EACH ROW EXECUTE FUNCTION payments_star_discount_guard();

COMMIT;
