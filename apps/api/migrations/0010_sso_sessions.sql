-- How long a device stays signed in through this provider. The session of a device
-- is opened after the browser is done, so the sign-in remembers the provider.
ALTER TABLE identity_providers ADD session_days integer NOT NULL DEFAULT 90 CHECK (session_days BETWEEN 1 AND 90);
ALTER TABLE device_signins ADD provider_id uuid REFERENCES identity_providers ON DELETE CASCADE;  -- NULL: a password
