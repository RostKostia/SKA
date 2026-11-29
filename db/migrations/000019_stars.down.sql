BEGIN;
DROP TABLE star_ledger;
DROP FUNCTION star_ledger_guard();
DROP FUNCTION star_ledger_immutable();
COMMIT;
