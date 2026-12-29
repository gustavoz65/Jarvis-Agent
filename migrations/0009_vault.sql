-- Logins the agent may use without seeing them. The secret is encrypted with a key that is not here.
CREATE TABLE logins (
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name       text NOT NULL,
    origin     text NOT NULL,
    username   text NOT NULL,
    has_code   boolean NOT NULL,
    secret     bytea NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, name)
);
