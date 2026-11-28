-- Live mode, part 2: the balance. Going live also removes the sample bank (the mock connection
-- and its account, 24 months of sample transactions, demo cash flows) and every made-up balance
-- change (mock or simulated snapshots, simulated payments). From then on the database refuses them.

BEGIN;

-- Removes the sample bank data. Returns how many bank transactions it removed.
CREATE FUNCTION purge_sample_bank() RETURNS integer
LANGUAGE plpgsql AS $$
DECLARE
    v_accts uuid[];
    v_txs   uuid[];
    v_cfs   uuid[];
    v_n     integer;
BEGIN
    SELECT coalesce(array_agg(a.id), '{}') INTO v_accts FROM bank_accounts a
    LEFT JOIN bank_connections c ON c.id = a.bank_connection_id
    WHERE c.provider = 'mock' OR a.boc_account_id LIKE 'sample-%';

    SELECT coalesce(array_agg(t.id), '{}') INTO v_txs FROM bank_transactions t
    WHERE t.bank_account_id = ANY (v_accts) OR t.boc_transaction_id LIKE 'sim-%' OR t.boc_transaction_id LIKE 'sample-%';

    SELECT coalesce(array_agg(DISTINCT t.cashflow_id), '{}') INTO v_cfs FROM bank_transactions t
    WHERE t.id = ANY (v_txs) AND t.cashflow_id IS NOT NULL;

    DELETE FROM payment_suggestions WHERE bank_transaction_id = ANY (v_txs);
    -- A real payment once matched to a sample transaction keeps the payment, without the link.
    IF EXISTS (SELECT 1 FROM payments WHERE bank_transaction_id = ANY (v_txs)) THEN
        ALTER TABLE payments DISABLE TRIGGER payments_guard;
        UPDATE payments SET bank_transaction_id = NULL WHERE bank_transaction_id = ANY (v_txs);
        ALTER TABLE payments ENABLE TRIGGER payments_guard;
    END IF;
    DELETE FROM bank_transactions WHERE id = ANY (v_txs);
    GET DIAGNOSTICS v_n = ROW_COUNT;

    -- Made-up balance changes on any account, then the sample accounts and connection.
    DELETE FROM balance_snapshots WHERE source IN ('mock', 'simulated');
    DELETE FROM bank_accounts WHERE id = ANY (v_accts);
    DELETE FROM bank_connections WHERE provider = 'mock';

    -- Demo cash flows, and recurring ones learned only from the sample history.
    DELETE FROM cashflows WHERE source = 'demo'
       OR (id = ANY (v_cfs) AND source = 'detected' AND NOT EXISTS (SELECT 1 FROM bank_transactions t WHERE t.cashflow_id = cashflows.id));

    -- The forecast was computed from the sample: drop it, it is recomputed from real data.
    DELETE FROM forecast_runs;

    -- A real account becomes primary if the sample one was.
    IF NOT EXISTS (SELECT 1 FROM bank_accounts WHERE is_primary) THEN
        UPDATE bank_accounts SET is_primary = true
        WHERE id = (SELECT id FROM bank_accounts ORDER BY created_at LIMIT 1);
    END IF;
    RETURN v_n;
END $$;

-- Going live removes the sample bank too.
CREATE OR REPLACE FUNCTION go_live() RETURNS integer
LANGUAGE plpgsql AS $$
DECLARE
    v_ids uuid[];
    v_n   integer;
BEGIN
    SELECT coalesce(array_agg(id), '{}') INTO v_ids FROM sample_invoices;
    DELETE FROM payment_initiations WHERE invoice_id = ANY (v_ids);
    DELETE FROM payment_declarations WHERE invoice_id = ANY (v_ids);
    DELETE FROM payment_suggestions WHERE invoice_id = ANY (v_ids);
    DELETE FROM payments WHERE invoice_id = ANY (v_ids);
    DELETE FROM financing_offer_invoices WHERE invoice_id = ANY (v_ids);
    DELETE FROM outbound_messages WHERE invoice_id = ANY (v_ids);
    UPDATE invoices SET financed_by_offer_id = NULL WHERE id = ANY (v_ids) AND financed_by_offer_id IS NOT NULL;
    DELETE FROM invoices WHERE id = ANY (v_ids);
    GET DIAGNOSTICS v_n = ROW_COUNT;
    PERFORM purge_sample_bank();
    UPDATE company SET live = true;
    RETURN v_n;
END $$;

-- Once live: no mock bank, no made-up balance.
CREATE FUNCTION bank_no_mock_when_live() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    v_fake boolean := false;
BEGIN
    IF NOT coalesce((SELECT live FROM company), false) THEN
        RETURN NEW;
    END IF;
    IF TG_TABLE_NAME = 'balance_snapshots' THEN
        v_fake := NEW.source IN ('mock', 'simulated');
    ELSIF TG_TABLE_NAME = 'bank_connections' THEN
        v_fake := NEW.provider = 'mock';
    ELSIF TG_TABLE_NAME = 'bank_transactions' THEN
        v_fake := NEW.boc_transaction_id LIKE 'sim-%' OR NEW.boc_transaction_id LIKE 'sample-%';
    END IF;
    IF v_fake THEN
        RAISE EXCEPTION 'Kerdos is live: the balance comes only from the bank' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER balance_snapshots_no_mock_when_live BEFORE INSERT OR UPDATE ON balance_snapshots
    FOR EACH ROW EXECUTE FUNCTION bank_no_mock_when_live();
CREATE TRIGGER bank_connections_no_mock_when_live BEFORE INSERT OR UPDATE ON bank_connections
    FOR EACH ROW EXECUTE FUNCTION bank_no_mock_when_live();
CREATE TRIGGER bank_transactions_no_mock_when_live BEFORE INSERT OR UPDATE ON bank_transactions
    FOR EACH ROW EXECUTE FUNCTION bank_no_mock_when_live();

-- Already live: clean the bank now.
DO $$
BEGIN
    IF coalesce((SELECT live FROM company), false) THEN
        PERFORM purge_sample_bank();
    END IF;
END $$;

COMMIT;
