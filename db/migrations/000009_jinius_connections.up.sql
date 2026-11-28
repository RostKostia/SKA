-- A user's connection to Jinius. Jinius has no user login: the account is an OAuth2 client id and
-- secret. The secret is stored encrypted (AES-GCM, key from KERDOS_SECRET_KEY) and never in plain text.
CREATE TABLE jinius_connections (
    user_id           uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    environment       text        NOT NULL CHECK (environment IN ('integration', 'production')),
    client_id         text        NOT NULL CHECK (length(client_id) BETWEEN 1 AND 200),
    client_secret_enc bytea       NOT NULL,
    status            text        NOT NULL DEFAULT 'connected' CHECK (status IN ('connected', 'failed')),
    last_error        text,
    connected_at      timestamptz NOT NULL DEFAULT now(),
    last_checked_at   timestamptz
);
