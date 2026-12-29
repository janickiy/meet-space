-- Private to a single authenticated account. Keep consumed/deleted IDs without
-- payloads or signatures so replaying a signed PUT cannot resurrect a secret.
CREATE TABLE e2ee_sync (
    user_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('pair','recovery','backup','chunk')),
    id uuid NOT NULL,
    device_id uuid NOT NULL,
    revision bigint NOT NULL CHECK (revision BETWEEN 1 AND 9007199254740991),
    data bytea,
    signature bytea CHECK (octet_length(signature) = 64),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (user_id,kind,id),
    FOREIGN KEY (device_id,user_id) REFERENCES e2ee_devices(id,user_id),
    CHECK ((data IS NULL) = (signature IS NULL)),
    CHECK (revision = 1 OR kind = 'backup'),
    CHECK (octet_length(data) BETWEEN 1 AND
        CASE WHEN kind IN ('backup','chunk') THEN 655360 ELSE 8192 END)
);

CREATE INDEX e2ee_sync_live ON e2ee_sync(user_id,kind,updated_at DESC,id)
    WHERE data IS NOT NULL;
