-- Виконується після кожної міграції. Ролі: див. docs/architecture.md.
REVOKE ALL ON ALL TABLES IN SCHEMA public FROM sitka_public, sitka_admin;
GRANT USAGE ON SCHEMA public TO sitka_public, sitka_admin;

GRANT SELECT ON users, organizations, networks, nodes, network_access, active_nodes TO sitka_public;
GRANT SELECT, INSERT, DELETE ON sessions TO sitka_public;
GRANT INSERT, UPDATE (name, endpoints) ON nodes TO sitka_public;

GRANT SELECT, INSERT, UPDATE, DELETE ON
    users, admin_sessions, organizations, organization_members, groups, group_members,
    networks, network_users, network_groups, enrollment_keys, nodes TO sitka_admin;
GRANT SELECT ON network_access, active_nodes TO sitka_admin;
GRANT SELECT, INSERT ON audit_log TO sitka_admin;
