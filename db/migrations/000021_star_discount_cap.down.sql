BEGIN;
CREATE OR REPLACE FUNCTION payments_star_discount_guard() RETURNS trigger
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
ALTER TABLE star_redemptions DROP CONSTRAINT star_redemptions_cap_check;
ALTER TABLE star_redemptions DROP COLUMN max_cents;
COMMIT;
