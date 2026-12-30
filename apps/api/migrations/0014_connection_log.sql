-- Sign-ins of people and connections of devices to networks. No foreign keys: an entry outlives what it describes.
CREATE TABLE connection_log (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at              timestamptz NOT NULL DEFAULT now(),
    event           text NOT NULL CHECK (event IN ('sign_in', 'connect')),
    ok              boolean NOT NULL,
    reason          text,                      -- why it was refused
    user_id         uuid,                      -- NULL: a server, or nobody has such an address
    who             text NOT NULL,             -- the email, or the server key
    device          text NOT NULL,
    organization_id uuid,                      -- NULL: a sign-in, which belongs to no organization
    network         text,
    address         inet
);
CREATE INDEX ON connection_log (organization_id, id);
CREATE INDEX ON connection_log (user_id, id);
CREATE INDEX ON connection_log (at);
