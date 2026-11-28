-- Kerdos: export the books to Google Sheets. An owner connects Google Drive once (OAuth with the
-- drive.file scope, so Kerdos can only touch files it created); the refresh token is stored
-- encrypted in google_tokens. Each owner gets one spreadsheet, rewritten on every export.
BEGIN;

-- A third purpose for Google OAuth: asking a signed-in owner for Drive access.
ALTER TABLE oauth_states DROP CONSTRAINT oauth_states_purpose_check;
ALTER TABLE oauth_states ADD CONSTRAINT oauth_states_purpose_check CHECK (purpose IN ('signin', 'link', 'sheets'));
ALTER TABLE oauth_states DROP CONSTRAINT oauth_states_check;
ALTER TABLE oauth_states ADD CONSTRAINT oauth_states_check CHECK ((purpose IN ('link', 'sheets')) = (user_id IS NOT NULL));

-- The Google account whose Drive holds the export. It can differ from the sign-in account,
-- and an account that signs in with a password has none.
ALTER TABLE google_tokens ADD COLUMN account_email text;

-- One spreadsheet per user: with drive.file, only the Google grant that created a file can
-- write to it again, so the spreadsheet belongs to whoever exported it.
CREATE TABLE sheet_exports (
    user_id           uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    spreadsheet_id    text        NOT NULL,
    spreadsheet_url   text        NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    last_exported_at  timestamptz  -- NULL: created, but filling it failed so far
);

COMMIT;
