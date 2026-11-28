BEGIN;
DROP TRIGGER balance_snapshots_no_mock_when_live ON balance_snapshots;
DROP TRIGGER bank_connections_no_mock_when_live ON bank_connections;
DROP TRIGGER bank_transactions_no_mock_when_live ON bank_transactions;
DROP FUNCTION bank_no_mock_when_live();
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
    UPDATE company SET live = true;
    RETURN v_n;
END $$;
DROP FUNCTION purge_sample_bank();
COMMIT;
