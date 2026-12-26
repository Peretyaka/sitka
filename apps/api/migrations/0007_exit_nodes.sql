-- People may reach the internet through such a node if its owner has allowed it too.
ALTER TABLE nodes
    ADD exit boolean NOT NULL DEFAULT false,
    ADD CHECK (gateway_id IS NULL OR NOT exit);

CREATE OR REPLACE VIEW active_nodes AS
SELECT n.id, n.network_id, n.name, u.email AS user_email, n.public_key, n.ip, n.gateway_id, n.endpoint, n.exit
FROM nodes n
LEFT JOIN users u ON u.id = n.user_id
WHERE n.user_id IS NULL
   OR EXISTS (SELECT FROM network_access a WHERE a.network_id = n.network_id AND a.user_id = n.user_id);
