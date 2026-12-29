-- The board: work the user and the agent share. The cards of the agent run as background tasks.
-- Cards are numbered per user, and every key carries the user, so nothing can point into another board.
CREATE TABLE cards (
    user_id         uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    number          int NOT NULL,
    title           text NOT NULL,
    body            text NOT NULL DEFAULT '',
    project         text NOT NULL DEFAULT '',
    priority        int NOT NULL DEFAULT 0,
    status          text NOT NULL CHECK (status IN ('triage', 'todo', 'scheduled', 'ready', 'running', 'blocked', 'review', 'done', 'archived')),
    assignee        text NOT NULL CHECK (assignee IN ('agent', 'user')),
    reviewer        text NOT NULL DEFAULT 'user' CHECK (reviewer IN ('agent', 'user')),
    skills          text[] NOT NULL DEFAULT '{}',
    -- Why it waits, and since when it may continue on its own.
    reason          text NOT NULL DEFAULT '',
    block_kind      text NOT NULL DEFAULT '',
    wake_at         timestamptz,
    -- What the last worker delivered.
    summary         text NOT NULL DEFAULT '',
    facts           jsonb,
    failures        int NOT NULL DEFAULT 0,
    blocks          int NOT NULL DEFAULT 0,
    rounds          int NOT NULL DEFAULT 0,
    -- The attempt in progress. Only its session may give the verdict.
    task_id         uuid REFERENCES tasks (id) ON DELETE SET NULL,
    session_id      uuid REFERENCES sessions (id) ON DELETE SET NULL,
    -- What the agent that created the card could do; NULL for a card of the user.
    permissions     text[],
    tools           text[],
    parent          int, -- the card whose worker created this one
    depth           int NOT NULL DEFAULT 0,
    idempotency_key text,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    finished_at     timestamptz,
    PRIMARY KEY (user_id, number),
    UNIQUE (user_id, idempotency_key)
);
CREATE INDEX cards_attention_idx ON cards (user_id) WHERE task_id IS NOT NULL OR status IN ('ready', 'scheduled', 'review');
CREATE INDEX cards_session_idx ON cards (session_id) WHERE session_id IS NOT NULL;

-- A card waits in todo until every card it depends on is over.
CREATE TABLE card_links (
    user_id uuid NOT NULL,
    parent  int NOT NULL,
    child   int NOT NULL CHECK (child <> parent),
    PRIMARY KEY (user_id, parent, child),
    FOREIGN KEY (user_id, parent) REFERENCES cards (user_id, number) ON DELETE CASCADE,
    FOREIGN KEY (user_id, child) REFERENCES cards (user_id, number) ON DELETE CASCADE
);
CREATE INDEX card_links_child_idx ON card_links (user_id, child);

-- Comments and everything else that happened to a card, in order.
CREATE TABLE card_events (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id    uuid NOT NULL,
    card       int NOT NULL,
    actor      text NOT NULL CHECK (actor IN ('user', 'agent', 'system')),
    kind       text NOT NULL,
    text       text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (user_id, card) REFERENCES cards (user_id, number) ON DELETE CASCADE
);
CREATE INDEX card_events_card_idx ON card_events (user_id, card, id);

CREATE TABLE card_files (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id    uuid NOT NULL,
    card       int NOT NULL,
    actor      text NOT NULL CHECK (actor IN ('user', 'agent')),
    name       text NOT NULL,
    source     text NOT NULL DEFAULT '',
    size       int NOT NULL,
    content    bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (user_id, card) REFERENCES cards (user_id, number) ON DELETE CASCADE
);
CREATE INDEX card_files_card_idx ON card_files (user_id, card);

UPDATE users SET permissions = permissions || '{board:read,board:write}';
