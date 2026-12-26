-- Only a platform admin manages providers: they vouch for email addresses,
-- so they can open the way into any account.
CREATE TABLE identity_providers (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind          text NOT NULL CHECK (kind IN ('oidc', 'github')),
    name          text NOT NULL UNIQUE,
    issuer        text NOT NULL,
    client_id     text NOT NULL,
    client_secret text NOT NULL,
    trust_email   boolean NOT NULL DEFAULT false,  -- accept an email without email_verified
    enabled       boolean NOT NULL DEFAULT true
);

-- The first sign-in finds the user by email, later ones by subject.
CREATE TABLE user_identities (
    provider_id uuid REFERENCES identity_providers ON DELETE CASCADE,
    subject     text,
    user_id     uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    PRIMARY KEY (provider_id, subject),
    UNIQUE (provider_id, user_id)
);

-- Sign-in on a device: the client polls with a secret, a person confirms the code in a browser.
CREATE TABLE device_signins (
    secret_hash bytea PRIMARY KEY,
    user_code   text NOT NULL UNIQUE,
    device_name text NOT NULL,
    user_id     uuid REFERENCES users ON DELETE CASCADE,  -- NULL: not confirmed yet
    expires_at  timestamptz NOT NULL
);

CREATE TABLE sso_states (
    state_hash  bytea PRIMARY KEY,
    provider_id uuid NOT NULL,
    verifier    text NOT NULL,
    nonce       text NOT NULL,
    user_code   text,                          -- NULL: sign-in to the admin panel
    expires_at  timestamptz NOT NULL
);

-- Counters of sign-in attempts, shared by all replicas.
CREATE TABLE attempts (
    key       text PRIMARY KEY,
    count     integer NOT NULL,
    resets_at timestamptz NOT NULL
);

-- Like the sessions, the state of an admin sign-in is out of reach of the public process.
CREATE TABLE admin_sso_states (LIKE sso_states INCLUDING ALL);
CREATE TABLE admin_attempts (LIKE attempts INCLUDING ALL);
ALTER TABLE admin_sso_states ADD FOREIGN KEY (provider_id) REFERENCES identity_providers ON DELETE CASCADE;
ALTER TABLE sso_states ADD FOREIGN KEY (provider_id) REFERENCES identity_providers ON DELETE CASCADE;

ALTER TABLE admin_sessions ADD mfa_at timestamptz;  -- NULL: the second factor is not confirmed yet
CREATE TABLE admin_totp (
    user_id   uuid PRIMARY KEY REFERENCES users ON DELETE CASCADE,
    secret    bytea NOT NULL,
    confirmed boolean NOT NULL DEFAULT false,
    last_step bigint NOT NULL DEFAULT 0        -- keeps a code from being used twice
);

-- Keys of devices removed by an admin: the daemon reconnects by itself, so
-- deleting the node is not enough.
CREATE TABLE removed_keys (
    network_id uuid REFERENCES networks ON DELETE CASCADE,
    public_key text,
    PRIMARY KEY (network_id, public_key)
);
