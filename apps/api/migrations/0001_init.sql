CREATE TABLE users (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email             text NOT NULL UNIQUE CHECK (email = lower(email)),
    name              text NOT NULL DEFAULT '',
    password_hash     text,                   -- NULL: вхід лише через SSO
    is_platform_admin boolean NOT NULL DEFAULT false,
    disabled_at       timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now()
);

-- Сесії клієнтів і адмінки в різних таблицях: публічний процес не має прав
-- на admin_sessions, тож не може видати собі адмінську сесію.
CREATE TABLE sessions (
    token_hash bytea PRIMARY KEY,             -- sha256 токена, сам токен не зберігаємо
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

-- Складені ключі нижче не дають зв'язати об'єкти різних організацій, а вихід
-- з організації каскадно забирає групи, доступи та вузли користувача.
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

-- Ключі реєстрації для серверів і CI, не прив'язаних до людини.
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

-- Вузол: пристрій в одній мережі, з окремим ключем WireGuard.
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
    organization_id uuid,                     -- без FK: запис переживає видалення
    actor_id        uuid NOT NULL,
    action          text NOT NULL,
    details         jsonb NOT NULL
);
CREATE INDEX ON audit_log (organization_id, id);

-- Єдине джерело правди про доступ людей до мереж.
CREATE VIEW network_access AS
SELECT a.network_id, a.user_id
FROM (
    SELECT network_id, user_id FROM network_users
    UNION
    SELECT ng.network_id, gm.user_id
    FROM network_groups ng JOIN group_members gm USING (group_id)
) a
JOIN users u ON u.id = a.user_id AND u.disabled_at IS NULL;

-- Вузли, які зараз мають бути видимі в мережі.
CREATE VIEW active_nodes AS
SELECT n.id, n.network_id, n.name, u.email AS user_email, n.public_key, n.ip
FROM nodes n
LEFT JOIN users u ON u.id = n.user_id
LEFT JOIN enrollment_keys k ON k.id = n.enrollment_key_id
WHERE (n.enrollment_key_id IS NOT NULL AND k.revoked_at IS NULL)
   OR EXISTS (SELECT FROM network_access a WHERE a.network_id = n.network_id AND a.user_id = n.user_id);
