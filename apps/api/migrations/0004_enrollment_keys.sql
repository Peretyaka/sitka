-- Ключ є обліковими даними сервера на весь час його роботи: відкликати ключ
-- означає видалити його разом із вузлами. expires_at і used_at обмежують лише
-- реєстрацію нових пристроїв.
ALTER TABLE enrollment_keys
    ADD created_at timestamptz NOT NULL DEFAULT now(),
    ADD used_at timestamptz,
    ADD UNIQUE (network_id, name);

CREATE OR REPLACE VIEW active_nodes AS
SELECT n.id, n.network_id, n.name, u.email AS user_email, n.public_key, n.ip
FROM nodes n
LEFT JOIN users u ON u.id = n.user_id
WHERE n.enrollment_key_id IS NOT NULL
   OR EXISTS (SELECT FROM network_access a WHERE a.network_id = n.network_id AND a.user_id = n.user_id);
ALTER TABLE enrollment_keys DROP COLUMN revoked_at;
