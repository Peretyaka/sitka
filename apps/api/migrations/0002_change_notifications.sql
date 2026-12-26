-- Tells the coordinator about changes in networks and closed sessions.
-- Payload: {"network": id} or {"session": sha256 of the token}.
CREATE FUNCTION notify_network(id uuid) RETURNS void LANGUAGE sql AS
$$ SELECT pg_notify('sitka', json_build_object('network', id)::text) $$;

-- For tables with a network_id column.
CREATE FUNCTION network_row_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        PERFORM notify_network(OLD.network_id);
    ELSE
        PERFORM notify_network(NEW.network_id);
    END IF;
    RETURN NULL;
END $$;
CREATE TRIGGER changed AFTER INSERT OR UPDATE OR DELETE ON nodes           FOR EACH ROW EXECUTE FUNCTION network_row_changed();
CREATE TRIGGER changed AFTER INSERT OR UPDATE OR DELETE ON network_users   FOR EACH ROW EXECUTE FUNCTION network_row_changed();
CREATE TRIGGER changed AFTER INSERT OR UPDATE OR DELETE ON network_groups  FOR EACH ROW EXECUTE FUNCTION network_row_changed();
CREATE TRIGGER changed AFTER INSERT OR UPDATE OR DELETE ON enrollment_keys FOR EACH ROW EXECUTE FUNCTION network_row_changed();

CREATE FUNCTION network_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM notify_network(OLD.id);
    RETURN NULL;
END $$;
CREATE TRIGGER changed AFTER UPDATE OR DELETE ON networks FOR EACH ROW EXECUTE FUNCTION network_changed();

CREATE FUNCTION group_member_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM notify_network(network_id) FROM network_groups
    WHERE group_id = CASE WHEN TG_OP = 'DELETE' THEN OLD.group_id ELSE NEW.group_id END;
    RETURN NULL;
END $$;
CREATE TRIGGER changed AFTER INSERT OR UPDATE OR DELETE ON group_members FOR EACH ROW EXECUTE FUNCTION group_member_changed();

CREATE FUNCTION user_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM notify_network(network_id) FROM nodes WHERE user_id = NEW.id;
    RETURN NULL;
END $$;
CREATE TRIGGER changed AFTER UPDATE OF disabled_at, email ON users FOR EACH ROW EXECUTE FUNCTION user_changed();

CREATE FUNCTION session_closed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_notify('sitka', json_build_object('session', encode(OLD.token_hash, 'hex'))::text);
    RETURN NULL;
END $$;
CREATE TRIGGER closed AFTER DELETE ON sessions FOR EACH ROW EXECUTE FUNCTION session_closed();
