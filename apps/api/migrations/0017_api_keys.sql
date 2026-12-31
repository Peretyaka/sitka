-- Keys with which scripts manage an organization. They belong to it, not to the person who made them.
CREATE TABLE api_keys (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations ON DELETE CASCADE,
    name            text NOT NULL,
    token_hash      bytea NOT NULL UNIQUE,
    scope           text NOT NULL CHECK (scope IN ('read', 'networks', 'members', 'all')),
    created_by      uuid REFERENCES users ON DELETE SET NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    expires_at      timestamptz NOT NULL,
    used_at         timestamptz,
    UNIQUE (organization_id, name)
);

-- For actors that are not people. It outlives the key.
ALTER TABLE audit_log ADD actor_name text;
