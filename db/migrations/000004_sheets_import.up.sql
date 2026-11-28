-- Kerdos: import from Google Sheets. Each owner gets one import spreadsheet (created by Kerdos,
-- so the drive.file access is enough); imported cash flows are marked as such.
BEGIN;

CREATE TABLE sheet_imports (
    user_id           uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    spreadsheet_id    text        NOT NULL,
    spreadsheet_url   text        NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    last_imported_at  timestamptz
);

ALTER TABLE cashflows DROP CONSTRAINT cashflows_source_check;
ALTER TABLE cashflows ADD CONSTRAINT cashflows_source_check CHECK (source IN ('manual', 'detected', 'demo', 'import'));

COMMIT;
