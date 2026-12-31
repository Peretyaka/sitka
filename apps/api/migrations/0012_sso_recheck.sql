-- With recheck on, Sitka keeps a refresh token of each device and asks the provider every hour
-- whether the person may still sign in. Tokens are encrypted, see secrets.ts.
ALTER TABLE identity_providers ADD recheck boolean NOT NULL DEFAULT false;
ALTER TABLE device_signins ADD refresh_token text;
ALTER TABLE sessions
    ADD provider_id uuid REFERENCES identity_providers ON DELETE SET NULL,  -- NULL: a password, or the provider is deleted
    ADD refresh_token text,                                                 -- NULL: nothing to check with
    ADD checked_at timestamptz NOT NULL DEFAULT now();
CREATE INDEX ON sessions (checked_at) WHERE refresh_token IS NOT NULL;
