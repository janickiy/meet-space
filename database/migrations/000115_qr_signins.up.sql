-- Only the public offer and an opaque, recipient-encrypted approval are stored.
-- Reusing an expired ID cannot replay a signature because each row gets a new nonce.
CREATE TABLE auth_qr_requests (
    id uuid PRIMARY KEY,
    nonce uuid NOT NULL,
    origin text NOT NULL CHECK (char_length(origin) BETWEEN 1 AND 512),
    public_key bytea NOT NULL CHECK (octet_length(public_key) = 32),
    offer text NOT NULL CHECK (octet_length(offer) BETWEEN 1 AND 2048),
    signature bytea NOT NULL CHECK (octet_length(signature) = 64),
    expires_at timestamptz NOT NULL DEFAULT (clock_timestamp() + interval '5 minutes'),
    user_id uuid,
    session_id uuid REFERENCES auth_sessions(id) ON DELETE CASCADE,
    device_id uuid,
    approval text CHECK (octet_length(approval) BETWEEN 1 AND 8192),
    device_signature bytea CHECK (octet_length(device_signature) = 64),
    root_signature bytea CHECK (octet_length(root_signature) = 64),
    FOREIGN KEY (device_id, user_id) REFERENCES e2ee_devices(id, user_id) ON DELETE CASCADE,
    CHECK (num_nonnulls(user_id, session_id, device_id, approval, device_signature, root_signature) IN (0, 6))
);
CREATE INDEX auth_qr_expiry ON auth_qr_requests(expires_at);
CREATE INDEX auth_qr_session ON auth_qr_requests(session_id) WHERE session_id IS NOT NULL;
