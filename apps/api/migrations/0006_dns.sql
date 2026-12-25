-- Імена, які додав адмін. Імена пристроїв обчислює api (src/dns.ts).
CREATE TABLE network_records (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    network_id uuid NOT NULL REFERENCES networks ON DELETE CASCADE,
    name       text NOT NULL,
    ip         inet NOT NULL,
    UNIQUE (network_id, name)
);
CREATE TRIGGER changed AFTER INSERT OR UPDATE OR DELETE ON network_records FOR EACH ROW EXECUTE FUNCTION network_row_changed();
