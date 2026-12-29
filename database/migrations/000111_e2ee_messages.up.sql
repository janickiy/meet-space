-- Historical plaintext and call events keep their existing representation.
ALTER TABLE conversation_messages
    ADD COLUMN ciphertext bytea,
    ADD COLUMN e2ee_session_id uuid,
    ADD COLUMN e2ee_device_id uuid,
    ADD CONSTRAINT conversation_message_encryption_shape CHECK (
        (ciphertext IS NULL AND e2ee_session_id IS NULL AND e2ee_device_id IS NULL)
        OR (ciphertext IS NOT NULL AND e2ee_session_id IS NOT NULL AND e2ee_device_id IS NOT NULL
            AND kind = 'text' AND text = '' AND deleted_at IS NULL AND forwarded_sender_name IS NULL
            AND octet_length(ciphertext) BETWEEN 32 AND 49152
            AND substring(ciphertext FROM 1 FOR 4) = decode('00010002', 'hex'))
    ),
    ADD CONSTRAINT conversation_message_session_fk
        FOREIGN KEY (e2ee_session_id, conversation_id) REFERENCES e2ee_sessions(id, conversation_id),
    ADD CONSTRAINT conversation_message_device_fk
        FOREIGN KEY (e2ee_device_id, sender_user_id) REFERENCES e2ee_devices(id, user_id);

-- During rolling updates, older API instances can still write plaintext.
-- Serialize these writes with the first MLS session and reject mode mismatches.
CREATE FUNCTION enforce_conversation_message_mode() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    encrypted boolean;
BEGIN
    SELECT e2ee_enabled INTO STRICT encrypted FROM conversations WHERE id = NEW.conversation_id FOR SHARE;
    IF encrypted <> (NEW.ciphertext IS NOT NULL) THEN
        RAISE EXCEPTION 'conversation message encryption mode mismatch' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER conversation_message_mode
BEFORE INSERT OR UPDATE OF text, ciphertext, deleted_at ON conversation_messages
FOR EACH ROW WHEN (NEW.kind = 'text' AND NEW.deleted_at IS NULL)
EXECUTE FUNCTION enforce_conversation_message_mode();
