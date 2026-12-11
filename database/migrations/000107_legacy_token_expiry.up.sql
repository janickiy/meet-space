ALTER TABLE auth_legacy_tokens ADD COLUMN expires_at timestamptz;
CREATE INDEX auth_legacy_tokens_expiry ON auth_legacy_tokens (expires_at, token_hash)
    WHERE expires_at IS NOT NULL AND revoked_at IS NOT NULL;
