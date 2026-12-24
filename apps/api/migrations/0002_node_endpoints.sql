-- Адреси, за якими вузол доступний напряму. Тимчасово, доки їх не передає coordinator.
ALTER TABLE nodes ADD COLUMN endpoints text[] NOT NULL DEFAULT '{}';

CREATE OR REPLACE VIEW active_nodes AS
SELECT n.id, n.network_id, n.name, u.email AS user_email, n.public_key, n.ip, n.endpoints
FROM nodes n
LEFT JOIN users u ON u.id = n.user_id
LEFT JOIN enrollment_keys k ON k.id = n.enrollment_key_id
WHERE (n.enrollment_key_id IS NOT NULL AND k.revoked_at IS NULL)
   OR EXISTS (SELECT FROM network_access a WHERE a.network_id = n.network_id AND a.user_id = n.user_id);
