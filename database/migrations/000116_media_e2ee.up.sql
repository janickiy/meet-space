-- SFU policy is fixed before the first media connection or server-side recording.
ALTER TABLE conferences
    ADD COLUMN media_e2ee boolean NOT NULL DEFAULT false,
    ADD COLUMN media_policy_locked boolean NOT NULL DEFAULT false;
UPDATE conferences SET media_e2ee = true WHERE kind = 'direct_call';
UPDATE conferences SET media_policy_locked = true WHERE status = 'active';

-- Only signed, public MLS KeyPackages, never microphone/camera keys. Keep a
-- tombstone after explicit leave to prevent replay of a retired package.
CREATE TABLE media_e2ee_peers (
    conference_id uuid NOT NULL REFERENCES conferences(id) ON DELETE CASCADE,
    peer_id uuid NOT NULL,
    user_id uuid NOT NULL,
    device_id uuid NOT NULL,
    ephemeral bytea NOT NULL CHECK (octet_length(ephemeral) BETWEEN 32 AND 4096),
    signature bytea NOT NULL CHECK (octet_length(signature) = 64),
    touched_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    departed boolean NOT NULL DEFAULT false,
    PRIMARY KEY (conference_id, peer_id),
    FOREIGN KEY (device_id, user_id) REFERENCES e2ee_devices(id, user_id) ON DELETE CASCADE
);
CREATE INDEX media_e2ee_active_peers ON media_e2ee_peers(conference_id,touched_at) WHERE NOT departed;

-- A random version is assigned afresh even if the exact same roster returns.
CREATE TABLE media_e2ee_state (
    conference_id uuid PRIMARY KEY REFERENCES conferences(id) ON DELETE CASCADE,
    version uuid NOT NULL,
    roster_digest bytea NOT NULL CHECK (octet_length(roster_digest) = 32),
    peer_id uuid,
    data bytea CHECK (octet_length(data) BETWEEN 1 AND 131072),
    signature bytea CHECK (octet_length(signature) = 64),
    CHECK ((data IS NULL) = (signature IS NULL) AND (data IS NULL) = (peer_id IS NULL))
);

-- A recording's signed header carries client-wrapped file keys. The signed
-- final manifest replaces it only after the ordered parts have been stored.
CREATE TABLE media_e2ee_recordings (
    id uuid PRIMARY KEY,
    object_id uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    conference_id uuid NOT NULL REFERENCES conferences(id),
    user_id uuid NOT NULL REFERENCES users(id),
    device_id uuid NOT NULL,
    root_key bytea NOT NULL CHECK (octet_length(root_key) = 32),
    public_key bytea NOT NULL CHECK (octet_length(public_key) = 32),
    certificate bytea NOT NULL CHECK (octet_length(certificate) = 64),
    data bytea NOT NULL CHECK (octet_length(data) BETWEEN 1 AND 131072),
    signature bytea NOT NULL CHECK (octet_length(signature) = 64),
    status text NOT NULL DEFAULT 'recording' CHECK (status IN ('recording','ready','interrupted','deleting')),
    parts integer NOT NULL DEFAULT 0 CHECK (parts BETWEEN 0 AND 20000),
    size bigint NOT NULL DEFAULT 0 CHECK (size BETWEEN 0 AND 10737418240),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE UNIQUE INDEX media_e2ee_single_recording ON media_e2ee_recordings(conference_id) WHERE status = 'recording';
CREATE INDEX media_e2ee_recordings_by_room ON media_e2ee_recordings(conference_id,created_at DESC);

CREATE TABLE media_e2ee_parts (
    recording_id uuid NOT NULL REFERENCES media_e2ee_recordings(id) ON DELETE CASCADE,
    part integer NOT NULL CHECK (part >= 0),
    digest bytea NOT NULL CHECK (octet_length(digest) = 32),
    PRIMARY KEY (recording_id, part)
);

-- Do not revive an old peer on a quick leave/rejoin or keep signed ephemeral
-- material and the encrypted MLS Welcome after the room is closed.
CREATE FUNCTION media_e2ee_member_left() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE media_e2ee_peers SET departed=true
      WHERE conference_id=NEW.conference_id AND user_id=NEW.user_id AND NOT departed;
    IF FOUND THEN
        DELETE FROM media_e2ee_state WHERE conference_id=NEW.conference_id;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER media_e2ee_member_left AFTER UPDATE OF status ON conference_participants
    FOR EACH ROW WHEN (OLD.status='joined' AND NEW.status<>'joined') EXECUTE FUNCTION media_e2ee_member_left();

CREATE FUNCTION media_e2ee_closed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM media_e2ee_peers WHERE conference_id=NEW.id;
    DELETE FROM media_e2ee_state WHERE conference_id=NEW.id;
    RETURN NEW;
END $$;
CREATE TRIGGER media_e2ee_closed AFTER UPDATE OF status ON conferences
    FOR EACH ROW WHEN (NEW.status IN ('finished','cancelled') AND NEW.status<>OLD.status)
    EXECUTE FUNCTION media_e2ee_closed();
