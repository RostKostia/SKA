-- A star discount takes a percent off the next bill but never more than a fixed amount (50 euros).
-- Each discount keeps the terms it was bought with.

BEGIN;

ALTER TABLE star_redemptions ADD COLUMN max_cents bigint CHECK (max_cents > 0);
UPDATE star_redemptions SET max_cents = 5000 WHERE kind = 'discount';
ALTER TABLE star_redemptions ADD CONSTRAINT star_redemptions_cap_check CHECK ((kind = 'discount') = (max_cents IS NOT NULL));

CREATE OR REPLACE FUNCTION payments_star_discount_guard() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.basis = 'star_discount' AND NOT EXISTS (
        SELECT 1 FROM star_redemptions r JOIN invoices i ON i.id = NEW.invoice_id
        WHERE r.id = NEW.star_redemption_id AND r.kind = 'discount' AND r.status = 'used' AND r.invoice_id = NEW.invoice_id
          AND i.direction = 'payable' AND NEW.amount_cents <= least(i.amount_cents * r.percent / 100, r.max_cents)) THEN
        RAISE EXCEPTION 'a star discount needs a used discount for this bill' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;

COMMIT;
