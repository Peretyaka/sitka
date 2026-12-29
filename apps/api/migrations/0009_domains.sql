-- Sites that people reach through a node. A domain covers its subdomains as well.
-- The device stands in for them with addresses of a range of its own, chosen by the slot.
ALTER TABLE nodes
    ADD domains_slot smallint CHECK (domains_slot BETWEEN 0 AND 15),
    ADD UNIQUE (network_id, domains_slot),
    ADD CHECK (gateway_id IS NULL OR domains_slot IS NULL);

CREATE TABLE network_domains (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    network_id uuid NOT NULL,
    node_id    uuid NOT NULL,
    domain     text NOT NULL,
    UNIQUE (network_id, domain),
    FOREIGN KEY (network_id, node_id) REFERENCES nodes (network_id, id) ON DELETE CASCADE
);
CREATE TRIGGER changed AFTER INSERT OR UPDATE OR DELETE ON network_domains FOR EACH ROW EXECUTE FUNCTION network_row_changed();

CREATE OR REPLACE VIEW active_nodes AS
SELECT n.id, n.network_id, n.name, u.email AS user_email, n.public_key, n.ip, n.gateway_id, n.endpoint, n.exit, n.domains_slot
FROM nodes n
LEFT JOIN users u ON u.id = n.user_id
WHERE n.user_id IS NULL
   OR EXISTS (SELECT FROM network_access a WHERE a.network_id = n.network_id AND a.user_id = n.user_id);
