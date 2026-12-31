-- In a network that is not open only what rules allow can pass. Networks that exist stay open.
ALTER TABLE networks ADD open boolean NOT NULL DEFAULT true;
ALTER TABLE networks ALTER open SET DEFAULT false;

ALTER TABLE network_routes ADD UNIQUE (network_id, id);

-- "Who -> where, protocol and ports". A rule goes away together with what it names, so a
-- deletion can only close access.
CREATE TABLE access_rules (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL,
    network_id      uuid NOT NULL,
    from_kind       text NOT NULL CHECK (from_kind IN ('everyone', 'group', 'user', 'node')),
    from_group      uuid,
    from_user       uuid,
    from_node       uuid,
    to_kind         text NOT NULL CHECK (to_kind IN ('everything', 'node', 'route', 'internet')),
    to_node         uuid,                    -- also for internet: sites and the internet through this node
    to_route        uuid,
    protocol        text CHECK (protocol IN ('tcp', 'udp', 'icmp')),
    ports           text CHECK (ports IS NULL OR protocol IN ('tcp', 'udp')),  -- such as 80,8000-8100
    CHECK ((from_kind = 'group') = (from_group IS NOT NULL)),
    CHECK ((from_kind = 'user') = (from_user IS NOT NULL)),
    CHECK ((from_kind = 'node') = (from_node IS NOT NULL)),
    CHECK ((to_kind IN ('node', 'internet')) = (to_node IS NOT NULL)),
    CHECK ((to_kind = 'route') = (to_route IS NOT NULL)),
    CHECK (to_kind <> 'internet' OR protocol IS NULL),   -- sites need DNS as well
    UNIQUE NULLS NOT DISTINCT (network_id, from_kind, from_group, from_user, from_node, to_kind, to_node, to_route, protocol, ports),
    FOREIGN KEY (organization_id, network_id) REFERENCES networks (organization_id, id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id, from_group) REFERENCES groups (organization_id, id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id, from_user) REFERENCES organization_members ON DELETE CASCADE,
    FOREIGN KEY (network_id, from_node) REFERENCES nodes (network_id, id) ON DELETE CASCADE,
    FOREIGN KEY (network_id, to_node) REFERENCES nodes (network_id, id) ON DELETE CASCADE,
    FOREIGN KEY (network_id, to_route) REFERENCES network_routes (network_id, id) ON DELETE CASCADE
);
CREATE TRIGGER changed AFTER INSERT OR UPDATE OR DELETE ON access_rules FOR EACH ROW EXECUTE FUNCTION network_row_changed();

-- A group may stand in a rule of a network to which its people have access in another way.
CREATE OR REPLACE FUNCTION group_member_changed() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE changed uuid := CASE WHEN TG_OP = 'DELETE' THEN OLD.group_id ELSE NEW.group_id END;
BEGIN
    PERFORM notify_network(network_id) FROM (
        SELECT network_id FROM network_groups WHERE group_id = changed
        UNION SELECT network_id FROM access_rules WHERE from_group = changed
    ) n;
    RETURN NULL;
END $$;

-- Devices of the group, person or device that a rule names. The public process sees no more of groups than this.
CREATE VIEW access_rule_nodes AS
SELECT r.id AS rule_id, n.id AS node_id
FROM access_rules r
JOIN nodes n ON n.network_id = r.network_id
WHERE n.id IN (SELECT id FROM active_nodes WHERE network_id = r.network_id)
  AND CASE r.from_kind
      WHEN 'group' THEN EXISTS (SELECT FROM group_members g WHERE g.group_id = r.from_group AND g.user_id = n.user_id)
      WHEN 'user' THEN n.user_id = r.from_user
      WHEN 'node' THEN n.id = r.from_node
      ELSE false END;
