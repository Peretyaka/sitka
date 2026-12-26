CREATE TABLE users (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email             text NOT NULL UNIQUE CHECK (email = lower(email)),
    name              text NOT NULL DEFAULT '',
    password_hash     text,                   -- NULL: sign-in only through SSO
    is_platform_admin boolean NOT NULL DEFAULT false,
    disabled_at       timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now()
);

-- Sessions of clients and of the admin panel are in different tables: the public process has no
-- rights on admin_sessions, so it cannot give itself an admin session.
CREATE TABLE sessions (
    token_hash bytea PRIMARY KEY,             -- sha256 of the token, the token itself is not stored
    user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);
CREATE TABLE admin_sessions (LIKE sessions INCLUDING ALL);
ALTER TABLE admin_sessions ADD FOREIGN KEY (user_id) REFERENCES users ON DELETE CASCADE;

CREATE TABLE organizations (
    id   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL UNIQUE
);

CREATE TABLE organization_members (
    organization_id uuid REFERENCES organizations ON DELETE CASCADE,
    user_id         uuid REFERENCES users ON DELETE CASCADE,
    role            text NOT NULL CHECK (role IN ('owner', 'admin', 'member')),
    PRIMARY KEY (organization_id, user_id)
);

-- The composite keys below keep objects of different organizations apart, and leaving an
-- organization removes the user's groups, access and nodes by cascade.
CREATE TABLE groups (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations ON DELETE CASCADE,
    name            text NOT NULL,
    UNIQUE (organization_id, name),
    UNIQUE (organization_id, id)
);

CREATE TABLE networks (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations ON DELETE CASCADE,
    name            text NOT NULL,
    cidr            cidr NOT NULL,
    UNIQUE (organization_id, name),
    UNIQUE (organization_id, id)
);

CREATE TABLE group_members (
    organization_id uuid NOT NULL,
    group_id        uuid,
    user_id         uuid,
    PRIMARY KEY (group_id, user_id),
    FOREIGN KEY (organization_id, group_id) REFERENCES groups (organization_id, id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id, user_id) REFERENCES organization_members ON DELETE CASCADE
);

CREATE TABLE network_users (
    organization_id uuid NOT NULL,
    network_id      uuid,
    user_id         uuid,
    PRIMARY KEY (network_id, user_id),
    FOREIGN KEY (organization_id, network_id) REFERENCES networks (organization_id, id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id, user_id) REFERENCES organization_members ON DELETE CASCADE
);

CREATE TABLE network_groups (
    organization_id uuid NOT NULL,
    network_id      uuid,
    group_id        uuid,
    PRIMARY KEY (network_id, group_id),
    FOREIGN KEY (organization_id, network_id) REFERENCES networks (organization_id, id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id, group_id) REFERENCES groups (organization_id, id) ON DELETE CASCADE
);

-- Enrollment keys for servers and CI, not tied to a person.
CREATE TABLE enrollment_keys (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL,
    network_id      uuid NOT NULL,
    name            text NOT NULL,
    token_hash      bytea NOT NULL UNIQUE,
    reusable        boolean NOT NULL DEFAULT false,
    expires_at      timestamptz NOT NULL,
    revoked_at      timestamptz,
    FOREIGN KEY (organization_id, network_id) REFERENCES networks (organization_id, id) ON DELETE CASCADE
);

-- A node: a device in one network, with its own WireGuard key.
CREATE TABLE nodes (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id   uuid NOT NULL,
    network_id        uuid NOT NULL,
    user_id           uuid,
    enrollment_key_id uuid REFERENCES enrollment_keys ON DELETE CASCADE,
    name              text NOT NULL,
    public_key        text NOT NULL,
    ip                inet NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    CHECK ((user_id IS NULL) <> (enrollment_key_id IS NULL)),
    UNIQUE (network_id, public_key),
    UNIQUE (network_id, ip),
    FOREIGN KEY (organization_id, network_id) REFERENCES networks (organization_id, id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id, user_id) REFERENCES organization_members ON DELETE CASCADE
);

CREATE TABLE audit_log (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at              timestamptz NOT NULL DEFAULT now(),
    organization_id uuid,                     -- no foreign key: the entry outlives what it describes
    actor_id        uuid NOT NULL,
    action          text NOT NULL,
    details         jsonb NOT NULL
);
CREATE INDEX ON audit_log (organization_id, id);

-- The only source of truth about people's access to networks.
CREATE VIEW network_access AS
SELECT a.network_id, a.user_id
FROM (
    SELECT network_id, user_id FROM network_users
    UNION
    SELECT ng.network_id, gm.user_id
    FROM network_groups ng JOIN group_members gm USING (group_id)
) a
JOIN users u ON u.id = a.user_id AND u.disabled_at IS NULL;

-- Nodes that must be visible in a network now.
CREATE VIEW active_nodes AS
SELECT n.id, n.network_id, n.name, u.email AS user_email, n.public_key, n.ip
FROM nodes n
LEFT JOIN users u ON u.id = n.user_id
LEFT JOIN enrollment_keys k ON k.id = n.enrollment_key_id
WHERE (n.enrollment_key_id IS NOT NULL AND k.revoked_at IS NULL)
   OR EXISTS (SELECT FROM network_access a WHERE a.network_id = n.network_id AND a.user_id = n.user_id);
