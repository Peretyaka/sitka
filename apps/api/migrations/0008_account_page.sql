-- Пристрій – це сесія клієнта та вузли, які він зареєстрував. Людина бачить свої
-- пристрої та може вийти на будь-якому з них.
ALTER TABLE sessions
    ADD id         uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE,
    ADD kind       text NOT NULL DEFAULT 'device' CHECK (kind IN ('device', 'web')),  -- web: сторінка акаунта
    ADD name       text NOT NULL DEFAULT '',
    ADD created_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE nodes ADD session_id uuid REFERENCES sessions (id) ON DELETE SET NULL;
CREATE INDEX ON nodes (session_id);

-- Новий пароль закриває всі сесії. Публічний процес не бачить адмінських, тому це
-- робить БД з правами власника.
CREATE FUNCTION password_changed() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
    DELETE FROM sessions WHERE user_id = NEW.id;
    DELETE FROM admin_sessions WHERE user_id = NEW.id;
    RETURN NULL;
END $$;
CREATE TRIGGER password_changed AFTER UPDATE OF password_hash ON users FOR EACH ROW EXECUTE FUNCTION password_changed();

-- Секрети зберігаються зашифрованими. Рядки «plain:» шифрує крок міграції, див. secrets.ts.
UPDATE identity_providers SET client_secret = 'plain:' || encode(convert_to(client_secret, 'UTF8'), 'base64');
ALTER TABLE admin_totp ALTER secret TYPE text USING 'plain:' || encode(secret, 'base64');
