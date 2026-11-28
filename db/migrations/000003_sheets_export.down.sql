BEGIN;

DROP TABLE IF EXISTS sheet_exports;
ALTER TABLE google_tokens DROP COLUMN account_email;

DELETE FROM oauth_states WHERE purpose = 'sheets';
ALTER TABLE oauth_states DROP CONSTRAINT oauth_states_check;
ALTER TABLE oauth_states ADD CONSTRAINT oauth_states_check CHECK ((purpose = 'link') = (user_id IS NOT NULL));
ALTER TABLE oauth_states DROP CONSTRAINT oauth_states_purpose_check;
ALTER TABLE oauth_states ADD CONSTRAINT oauth_states_purpose_check CHECK (purpose IN ('signin', 'link'));

COMMIT;
