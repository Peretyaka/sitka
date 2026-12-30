-- Where people may sign in through this provider: from the app and the account page, in the admin panel, or both.
ALTER TABLE identity_providers ADD place text NOT NULL DEFAULT 'both' CHECK (place IN ('client', 'admin', 'both'));
