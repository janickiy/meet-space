-- Only real sign-ins have a pending client. Token refreshes, legacy bootstrap
-- and sessions issued before this migration have no new login to attribute.
ALTER TABLE auth_sessions
    ADD COLUMN login_ip inet,
    ADD COLUMN login_browser varchar(64),
    ADD COLUMN login_platform varchar(64);

-- A session can end before any E2EE device is connected. Discard its pending
-- data on every revocation path, including admin blocks and account erasure.
CREATE FUNCTION clear_pending_login() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.login_ip := NULL;
    NEW.login_browser := NULL;
    NEW.login_platform := NULL;
    RETURN NEW;
END $$;
CREATE TRIGGER auth_session_clear_login BEFORE UPDATE OF revoked_at
ON auth_sessions FOR EACH ROW WHEN (NEW.revoked_at IS NOT NULL AND OLD.login_ip IS NOT NULL)
EXECUTE FUNCTION clear_pending_login();

ALTER TABLE e2ee_devices
    ADD COLUMN last_login_at timestamptz,
    ADD COLUMN last_login_ip inet,
    ADD COLUMN browser varchar(64),
    ADD COLUMN platform varchar(64);
