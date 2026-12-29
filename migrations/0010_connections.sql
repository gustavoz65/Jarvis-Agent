-- Services that speak MCP. The address, the program and the credentials are encrypted with a key that
-- is not here, because the address of some services is itself a credential.
CREATE TABLE connections (
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name        text NOT NULL,
    target      text NOT NULL,
    trust_reads boolean NOT NULL,
    tools       jsonb NOT NULL,
    access      bytea NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, name)
);

-- Users that existed before connections get to use them, as new ones do.
UPDATE users SET permissions = permissions || '{connection:use}';
