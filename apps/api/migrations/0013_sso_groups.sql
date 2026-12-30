-- Rules such as "group Admins at the provider -> role admin" or "-> group Developers here".
CREATE TABLE provider_rules (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider_id     uuid NOT NULL REFERENCES identity_providers ON DELETE CASCADE,
    external        text NOT NULL,             -- the group as the provider spells it
    organization_id uuid NOT NULL REFERENCES organizations ON DELETE CASCADE,
    role            text CHECK (role IN ('admin', 'member')),  -- never owner
    group_id        uuid,
    CHECK ((role IS NULL) <> (group_id IS NULL)),
    UNIQUE NULLS NOT DISTINCT (provider_id, external, organization_id, role, group_id),
    FOREIGN KEY (organization_id, group_id) REFERENCES groups (organization_id, id) ON DELETE CASCADE
);
ALTER TABLE identity_providers ADD create_accounts boolean NOT NULL DEFAULT false;

-- The public process may not change access. These functions let it apply the rules and nothing more.

-- Makes memberships of a person match the groups at the provider. Touches only the groups and
-- the admin role that rules of this provider name; owners stay owners, members stay members.
CREATE FUNCTION apply_provider_rules(provider uuid, person uuid, external_groups text[]) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
    PERFORM FROM users WHERE id = person FOR UPDATE;  -- one at a time

    WITH added AS (
        INSERT INTO organization_members (organization_id, user_id, role)
        SELECT DISTINCT r.organization_id, person, 'member' FROM provider_rules r
        WHERE r.provider_id = provider AND r.external = ANY (external_groups)
        ON CONFLICT DO NOTHING RETURNING organization_id
    )
    INSERT INTO audit_log (organization_id, actor_id, action, details)
    SELECT organization_id, person, 'sso.member.add', jsonb_build_object('user_id', person) FROM added;

    WITH wanted AS (
        SELECT r.organization_id, CASE WHEN bool_or(r.external = ANY (external_groups)) THEN 'admin' ELSE 'member' END AS role
        FROM provider_rules r WHERE r.provider_id = provider AND r.role = 'admin' GROUP BY r.organization_id
    ), changed AS (
        UPDATE organization_members m SET role = w.role FROM wanted w
        WHERE m.organization_id = w.organization_id AND m.user_id = person AND m.role <> 'owner' AND m.role <> w.role
        RETURNING m.organization_id, m.role
    )
    INSERT INTO audit_log (organization_id, actor_id, action, details)
    SELECT organization_id, person, 'sso.member.role', jsonb_build_object('user_id', person, 'role', role) FROM changed;

    WITH removed AS (
        DELETE FROM group_members g WHERE g.user_id = person
            AND g.group_id IN (SELECT r.group_id FROM provider_rules r WHERE r.provider_id = provider)
            AND g.group_id NOT IN (SELECT r.group_id FROM provider_rules r
                WHERE r.provider_id = provider AND r.group_id IS NOT NULL AND r.external = ANY (external_groups))
        RETURNING g.organization_id, g.group_id
    )
    INSERT INTO audit_log (organization_id, actor_id, action, details)
    SELECT organization_id, person, 'sso.group.remove', jsonb_build_object('user_id', person, 'group_id', group_id) FROM removed;

    WITH added AS (
        INSERT INTO group_members (organization_id, group_id, user_id)
        SELECT DISTINCT r.organization_id, r.group_id, person FROM provider_rules r
        WHERE r.provider_id = provider AND r.group_id IS NOT NULL AND r.external = ANY (external_groups)
        ON CONFLICT DO NOTHING RETURNING organization_id, group_id
    )
    INSERT INTO audit_log (organization_id, actor_id, action, details)
    SELECT organization_id, person, 'sso.group.add', jsonb_build_object('user_id', person, 'group_id', group_id) FROM added;
END $$;

-- Creates an account for somebody whom a rule lets in. NULL: it is not allowed, or the address is taken.
CREATE FUNCTION create_provider_user(provider uuid, address text, external_groups text[]) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE person uuid;
BEGIN
    IF NOT EXISTS (
        SELECT FROM identity_providers p JOIN provider_rules r ON r.provider_id = p.id
        WHERE p.id = provider AND p.enabled AND p.create_accounts AND r.external = ANY (external_groups)
    ) THEN RETURN NULL; END IF;
    INSERT INTO users (email) VALUES (address) ON CONFLICT DO NOTHING RETURNING id INTO person;
    IF person IS NOT NULL THEN
        INSERT INTO audit_log (actor_id, action, details)
        VALUES (person, 'sso.user.create', jsonb_build_object('user_id', person, 'email', address, 'provider_id', provider));
    END IF;
    RETURN person;
END $$;
