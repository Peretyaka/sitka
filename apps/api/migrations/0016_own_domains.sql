-- A real domain, such as internal.example.com, for which clients of a network know private names.
-- Each person turns it on, or an admin could quietly replace the sites of others.
CREATE TABLE network_zones (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    network_id uuid NOT NULL REFERENCES networks ON DELETE CASCADE,
    domain     text NOT NULL,
    UNIQUE (network_id, domain),
    UNIQUE (network_id, id)
);
CREATE TRIGGER changed AFTER INSERT OR UPDATE OR DELETE ON network_zones FOR EACH ROW EXECUTE FUNCTION network_row_changed();

-- Without a zone a record belongs to the names of the network, such as git.office.
ALTER TABLE network_records
    ADD zone_id uuid,
    ADD FOREIGN KEY (network_id, zone_id) REFERENCES network_zones (network_id, id) ON DELETE CASCADE,
    DROP CONSTRAINT network_records_network_id_name_key,
    ADD UNIQUE NULLS NOT DISTINCT (network_id, zone_id, name);
