-- The certificate authority of an organization: it vouches for names in .sitka and nothing else.
CREATE TABLE certificate_authorities (
    organization_id uuid PRIMARY KEY REFERENCES organizations ON DELETE CASCADE,
    name            text NOT NULL,        -- as in the certificate
    certificate     text NOT NULL,        -- PEM
    private_key     text NOT NULL,        -- sealed, see secrets.ts
    created_at      timestamptz NOT NULL DEFAULT now(),
    expires_at      timestamptz NOT NULL
);
