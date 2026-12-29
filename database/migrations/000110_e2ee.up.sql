-- Only public identity material, MLS KeyPackages and encrypted Welcomes live here.
-- Directory revisions invalidate a session on *any* device change, including an
-- add followed by a revoke before the next message.
CREATE TABLE e2ee_identities (
    user_id uuid PRIMARY KEY REFERENCES users(id),
    root_key bytea NOT NULL CHECK (octet_length(root_key) = 32),
    revision bigint NOT NULL DEFAULT 0 CHECK (revision >= 0)
);

CREATE TABLE e2ee_devices (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES e2ee_identities(user_id),
    label text NOT NULL CHECK (char_length(label) BETWEEN 1 AND 64),
    public_key bytea NOT NULL UNIQUE CHECK (octet_length(public_key) = 32),
    certificate bytea NOT NULL CHECK (octet_length(certificate) = 64),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    revoked_at timestamptz,
    UNIQUE (id, user_id)
);
CREATE INDEX e2ee_devices_owner ON e2ee_devices(user_id, created_at, id);

-- After consumption retain the ID and digest to reject replay under a new ID.
CREATE TABLE e2ee_key_packages (
    id uuid PRIMARY KEY,
    device_id uuid NOT NULL REFERENCES e2ee_devices(id),
    digest bytea NOT NULL UNIQUE CHECK (octet_length(digest) = 32),
    data bytea CHECK (octet_length(data) BETWEEN 1 AND 4096),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX e2ee_ready_packages ON e2ee_key_packages(device_id, created_at, id)
    WHERE data IS NOT NULL;

CREATE TABLE e2ee_sessions (
    id uuid PRIMARY KEY,
    conversation_id uuid NOT NULL REFERENCES conversations(id),
    device_id uuid NOT NULL REFERENCES e2ee_devices(id),
    welcome bytea NOT NULL CHECK (octet_length(welcome) BETWEEN 1 AND 655360),
    signature bytea NOT NULL CHECK (octet_length(signature) = 64),
    members jsonb NOT NULL,
    recipients jsonb NOT NULL,
    revisions jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (id, conversation_id)
);

CREATE TABLE e2ee_session_senders (
    session_id uuid NOT NULL REFERENCES e2ee_sessions(id),
    device_id uuid NOT NULL REFERENCES e2ee_devices(id),
    sent integer NOT NULL CHECK (sent BETWEEN 1 AND 512),
    PRIMARY KEY (session_id, device_id)
);

ALTER TABLE conversations
    ADD COLUMN e2ee_enabled boolean NOT NULL DEFAULT false,
    ADD COLUMN e2ee_session_id uuid,
    ADD CONSTRAINT e2ee_mode_required CHECK (e2ee_enabled OR e2ee_session_id IS NULL),
    ADD CONSTRAINT e2ee_current_session FOREIGN KEY (e2ee_session_id, id)
        REFERENCES e2ee_sessions(id, conversation_id);

-- Group mutations lock the conversation row. Invalidate in the same transaction,
-- even when the same account later rejoins. Keep the mandatory encryption flag.
CREATE FUNCTION e2ee_invalidate_membership() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.left_at IS NOT DISTINCT FROM OLD.left_at
        AND NEW.joined_at = OLD.joined_at AND NEW.user_id = OLD.user_id
        AND NEW.conversation_id = OLD.conversation_id THEN
        RETURN NULL;
    END IF;
    IF TG_OP <> 'INSERT' THEN
        UPDATE conversations SET e2ee_session_id = NULL
        WHERE id = OLD.conversation_id AND e2ee_session_id IS NOT NULL;
    END IF;
    IF TG_OP <> 'DELETE' THEN
        UPDATE conversations SET e2ee_session_id = NULL
        WHERE id = NEW.conversation_id AND e2ee_session_id IS NOT NULL;
    END IF;
    RETURN NULL;
END $$;
CREATE TRIGGER e2ee_membership_change
AFTER INSERT OR DELETE OR UPDATE OF left_at, joined_at, user_id, conversation_id
ON conversation_members FOR EACH ROW EXECUTE FUNCTION e2ee_invalidate_membership();

CREATE FUNCTION e2ee_device_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE e2ee_identities SET revision = revision + 1 WHERE user_id = NEW.user_id;
    RETURN NULL;
END $$;
CREATE TRIGGER e2ee_device_change AFTER INSERT OR UPDATE OF revoked_at
ON e2ee_devices FOR EACH ROW EXECUTE FUNCTION e2ee_device_revision();
