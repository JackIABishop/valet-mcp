-- 0002: revocable browser sessions.

-- Browser sessions are opaque bearer tokens. Only their SHA-256 digests are
-- stored, so a copied database cannot itself be used as a session cookie.
CREATE TABLE IF NOT EXISTS web_sessions (
    token_hash  BLOB PRIMARY KEY CHECK (length(token_hash) = 32),
    created_at  INTEGER NOT NULL,
    expires_at  INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_web_sessions_expires
    ON web_sessions(expires_at);
