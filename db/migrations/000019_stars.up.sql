-- Stars: a bonus for paying an invoice early. The receiver of an invoice, when they are a user, earns stars, more the
-- earlier it is paid and none after the due date. Every change of a balance is a row here, so the
-- balance is always the sum of a user's rows.

BEGIN;

CREATE TABLE star_ledger (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid        NOT NULL REFERENCES users (id),
    kind        text        NOT NULL CHECK (kind IN ('earned', 'spent')),
    stars       integer     NOT NULL CHECK (stars <> 0),
    payment_id  uuid        UNIQUE REFERENCES payments (id), -- the payment an 'earned' row was paid for
    invoice_id  uuid        REFERENCES invoices (id),
    note        text,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CHECK ((kind = 'earned') = (stars > 0)),
    CHECK ((kind = 'earned') = (payment_id IS NOT NULL))
);
CREATE INDEX star_ledger_user_idx ON star_ledger (user_id, created_at DESC);

-- A balance never goes below zero.
CREATE FUNCTION star_ledger_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.stars < 0 THEN
        PERFORM 1 FROM users WHERE id = NEW.user_id FOR UPDATE;
        IF coalesce((SELECT sum(stars) FROM star_ledger WHERE user_id = NEW.user_id), 0) + NEW.stars < 0 THEN
            RAISE EXCEPTION 'not enough stars' USING ERRCODE = 'check_violation';
        END IF;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER star_ledger_guard BEFORE INSERT ON star_ledger FOR EACH ROW EXECUTE FUNCTION star_ledger_guard();

-- The ledger is a history: rows are never changed or removed.
CREATE FUNCTION star_ledger_immutable() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'star_ledger rows cannot be changed or deleted' USING ERRCODE = 'check_violation';
END $$;
CREATE TRIGGER star_ledger_immutable BEFORE UPDATE OR DELETE ON star_ledger FOR EACH ROW EXECUTE FUNCTION star_ledger_immutable();


COMMIT;
