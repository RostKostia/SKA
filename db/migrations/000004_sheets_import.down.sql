BEGIN;

DROP TABLE IF EXISTS sheet_imports;
UPDATE cashflows SET source = 'manual' WHERE source = 'import';
ALTER TABLE cashflows DROP CONSTRAINT cashflows_source_check;
ALTER TABLE cashflows ADD CONSTRAINT cashflows_source_check CHECK (source IN ('manual', 'detected', 'demo'));

COMMIT;
