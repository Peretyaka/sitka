-- Runs after every migration. For the roles see docs/architecture.md.
REVOKE ALL ON ALL TABLES IN SCHEMA public FROM sitka_public, sitka_admin;
GRANT USAGE ON SCHEMA public TO sitka_public, sitka_admin;
GRANT SELECT ON schema_migrations TO sitka_public, sitka_admin;

GRANT SELECT ON users, organizations, networks, nodes, network_access, active_nodes TO sitka_public;
GRANT SELECT, INSERT, DELETE ON sessions TO sitka_public;
GRANT UPDATE (refresh_token, checked_at) ON sessions TO sitka_public;
GRANT INSERT, UPDATE (name, session_id), DELETE ON nodes TO sitka_public;
GRANT UPDATE (password_hash) ON users TO sitka_public; -- people change their own password; a trigger closes the sessions
GRANT SELECT ON identity_providers, removed_keys, enrollment_keys, network_routes, network_records, network_domains TO sitka_public;
GRANT UPDATE (used_at) ON enrollment_keys TO sitka_public;
GRANT SELECT, INSERT ON user_identities TO sitka_public;
GRANT SELECT, INSERT, UPDATE, DELETE ON device_signins, sso_states, attempts TO sitka_public;

GRANT SELECT, INSERT, UPDATE, DELETE ON
    users, admin_sessions, organizations, organization_members, groups, group_members,
    networks, network_users, network_groups, enrollment_keys, nodes,
    identity_providers, user_identities, admin_sso_states, admin_attempts, admin_totp, removed_keys, network_routes, network_records, network_domains TO sitka_admin;
GRANT SELECT (user_id), DELETE ON sessions TO sitka_admin;
GRANT SELECT ON network_access, active_nodes TO sitka_admin;
GRANT SELECT, INSERT ON audit_log TO sitka_admin;
