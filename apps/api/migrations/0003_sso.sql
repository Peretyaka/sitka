-- Провайдерами керує лише адмін платформи: вони підтверджують адреси пошти,
-- а отже можуть відкрити вхід у будь-який акаунт.
CREATE TABLE identity_providers (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind          text NOT NULL CHECK (kind IN ('oidc', 'github')),
    name          text NOT NULL UNIQUE,
    issuer        text NOT NULL,
    client_id     text NOT NULL,
    client_secret text NOT NULL,
    trust_email   boolean NOT NULL DEFAULT false,  -- приймати пошту без email_verified
    enabled       boolean NOT NULL DEFAULT true
);

-- Перший вхід шукає користувача за поштою, наступні – за subject.
CREATE TABLE user_identities (
    provider_id uuid REFERENCES identity_providers ON DELETE CASCADE,
    subject     text,
    user_id     uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    PRIMARY KEY (provider_id, subject),
    UNIQUE (provider_id, user_id)
);

-- Вхід на пристрої: клієнт опитує за секретом, людина підтверджує код у браузері.
CREATE TABLE device_signins (
    secret_hash bytea PRIMARY KEY,
    user_code   text NOT NULL UNIQUE,
    device_name text NOT NULL,
    user_id     uuid REFERENCES users ON DELETE CASCADE,  -- NULL: ще не підтверджено
    expires_at  timestamptz NOT NULL
);

CREATE TABLE sso_states (
    state_hash  bytea PRIMARY KEY,
    provider_id uuid NOT NULL,
    verifier    text NOT NULL,
    nonce       text NOT NULL,
    user_code   text,                          -- NULL: вхід в адмінку
    expires_at  timestamptz NOT NULL
);

-- Лічильники спроб входу, спільні для всіх реплік.
CREATE TABLE attempts (
    key       text PRIMARY KEY,
    count     integer NOT NULL,
    resets_at timestamptz NOT NULL
);

-- Як і сесії, стан адмінського входу недоступний публічному процесу.
CREATE TABLE admin_sso_states (LIKE sso_states INCLUDING ALL);
CREATE TABLE admin_attempts (LIKE attempts INCLUDING ALL);
ALTER TABLE admin_sso_states ADD FOREIGN KEY (provider_id) REFERENCES identity_providers ON DELETE CASCADE;
ALTER TABLE sso_states ADD FOREIGN KEY (provider_id) REFERENCES identity_providers ON DELETE CASCADE;

ALTER TABLE admin_sessions ADD mfa_at timestamptz;  -- NULL: другий фактор ще не підтверджено
CREATE TABLE admin_totp (
    user_id   uuid PRIMARY KEY REFERENCES users ON DELETE CASCADE,
    secret    bytea NOT NULL,
    confirmed boolean NOT NULL DEFAULT false,
    last_step bigint NOT NULL DEFAULT 0        -- не дає використати код двічі
);

-- Ключі пристроїв, які прибрав адмін: демон перепідключається сам, тож просто
-- видалити вузол замало.
CREATE TABLE removed_keys (
    network_id uuid REFERENCES networks ON DELETE CASCADE,
    public_key text,
    PRIMARY KEY (network_id, public_key)
);
