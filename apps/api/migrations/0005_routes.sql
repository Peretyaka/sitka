-- У такій мережі люди бачать лише сервери й роутери, але не одне одного.
ALTER TABLE networks ADD isolated boolean NOT NULL DEFAULT false;

-- Вузол-шлюз приймає звичайні WireGuard-пристрої (роутери) за цією адресою.
-- Такий пристрій належить не людині й не ключу, а шлюзу.
ALTER TABLE nodes
    ADD endpoint text UNIQUE,
    ADD gateway_id uuid,
    ADD UNIQUE (network_id, id),
    ADD FOREIGN KEY (network_id, gateway_id) REFERENCES nodes (network_id, id) ON DELETE CASCADE,
    DROP CONSTRAINT nodes_check,
    ADD CHECK (num_nonnulls(user_id, enrollment_key_id, gateway_id) = 1),
    ADD CHECK (gateway_id IS NULL OR endpoint IS NULL);

-- Підмережа, доступна через вузол. Перетини перевіряє api під блокуванням мережі.
CREATE TABLE network_routes (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    network_id uuid NOT NULL,
    node_id    uuid NOT NULL,
    cidr       cidr NOT NULL,
    UNIQUE (network_id, cidr),
    FOREIGN KEY (network_id, node_id) REFERENCES nodes (network_id, id) ON DELETE CASCADE
);
CREATE TRIGGER changed AFTER INSERT OR UPDATE OR DELETE ON network_routes FOR EACH ROW EXECUTE FUNCTION network_row_changed();

CREATE OR REPLACE VIEW active_nodes AS
SELECT n.id, n.network_id, n.name, u.email AS user_email, n.public_key, n.ip, n.gateway_id, n.endpoint
FROM nodes n
LEFT JOIN users u ON u.id = n.user_id
WHERE n.user_id IS NULL
   OR EXISTS (SELECT FROM network_access a WHERE a.network_id = n.network_id AND a.user_id = n.user_id);
