-- The original kind and per-kind payload size checks come from 000114.
ALTER TABLE e2ee_sync
    DROP CONSTRAINT e2ee_sync_kind_check,
    DROP CONSTRAINT e2ee_sync_check2,
    ADD CONSTRAINT e2ee_sync_kind_check CHECK (kind IN ('pair','recovery','backup','chunk','transfer')),
    ADD CONSTRAINT e2ee_sync_payload_size CHECK (octet_length(data) BETWEEN 1 AND
        CASE WHEN kind IN ('backup','chunk','transfer') THEN 655360 ELSE 8192 END);

CREATE INDEX e2ee_sync_transient ON e2ee_sync(updated_at)
    WHERE kind IN ('pair','transfer') AND data IS NOT NULL;
