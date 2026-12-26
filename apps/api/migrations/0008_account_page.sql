-- A device is a client session and the nodes it has registered. People see their own
-- devices and can sign out on any of them.
ALTER TABLE sessions
    ADD id         uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE,
    ADD kind       text NOT NULL DEFAULT 'device' CHECK (kind IN ('device', 'web')),  -- web: the account page
    ADD name       text NOT NULL DEFAULT '',
    ADD created_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE nodes ADD session_id uuid REFERENCES sessions (id) ON DELETE SET NULL;
CREATE INDEX ON nodes (session_id);

-- A new password closes all sessions. The public process does not see the admin ones, so the
-- database does it with the rights of the owner.
CREATE FUNCTION password_changed() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
    DELETE FROM sessions WHERE user_id = NEW.id;
    DELETE FROM admin_sessions WHERE user_id = NEW.id;
    RETURN NULL;
END $$;
CREATE TRIGGER password_changed AFTER UPDATE OF password_hash ON users FOR EACH ROW EXECUTE FUNCTION password_changed();

-- Secrets are stored encrypted. The migration step encrypts "plain:" rows, see secrets.ts.
UPDATE identity_providers SET client_secret = 'plain:' || encode(convert_to(client_secret, 'UTF8'), 'base64');
ALTER TABLE admin_totp ALTER secret TYPE text USING 'plain:' || encode(secret, 'base64');
