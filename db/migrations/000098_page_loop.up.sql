-- The page loop (ADR-037). The agent fixes one failing statement at a time in
-- a draft, the checks keep or discard each change, and a person reviews
-- pages. Nothing here stores a work item: what needs work is computed from
-- the checks. These tables hold only what cannot be computed.

-- Who is working a page, and why the agent stopped on it (D5, D10). One row
-- per page that a run has touched. A claim older than two hours is stale and
-- may be taken. stuck_reason is the agent's own words; it is cleared when a
-- person asks for another try.
CREATE TABLE page_work (
    playbook_id   BIGINT      PRIMARY KEY REFERENCES playbooks(id) ON DELETE CASCADE,
    claimed_by    TEXT        NOT NULL DEFAULT '',
    claimed_at    TIMESTAMPTZ,
    stuck_reason  TEXT        NOT NULL DEFAULT '',
    stuck_at      TIMESTAMPTZ,
    -- When a person last asked for another try. The two-tries count for a
    -- page move starts again from here.
    retry_at      TIMESTAMPTZ,
    retry_by      TEXT        NOT NULL DEFAULT ''
);

-- Every change the loop tried on a page, kept or discarded (D4). The page
-- screen's last-worked line and the discarded list read this. A change is
-- one or more moves judged together; each move is one row with the same
-- change_id.
CREATE TABLE page_steps (
    id             BIGSERIAL   PRIMARY KEY,
    change_id      BIGINT      NOT NULL,
    playbook_id    BIGINT      NOT NULL REFERENCES playbooks(id) ON DELETE CASCADE,
    statement_key  UUID,
    kind           TEXT        NOT NULL,
    check_code     TEXT        NOT NULL DEFAULT '',
    kept           BOOLEAN     NOT NULL,
    why            TEXT        NOT NULL DEFAULT '',
    made_by        TEXT        NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX page_steps_page_idx ON page_steps (playbook_id, created_at);
CREATE SEQUENCE page_change_seq;

-- A held page carries the date to look again (D5). A hold is a page flag of
-- kind 'held'; a page-level to-do is a page flag of kind 'todo' (D7). Both
-- block publishing like every open page flag.
ALTER TABLE page_flags ADD COLUMN look_again DATE;

-- A reference note on a statement (D7): it never blocks publishing and never
-- changes the page's state. A to-do is the existing reviewer note, which
-- does block. Filed against the durable key, so it follows the statement
-- from a draft to the live page.
CREATE TABLE statement_notes (
    id             BIGSERIAL   PRIMARY KEY,
    statement_key  UUID        NOT NULL,
    body           TEXT        NOT NULL CHECK (btrim(body) <> ''),
    filed_by       TEXT        NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    removed_by     TEXT        NOT NULL DEFAULT '',
    removed_at     TIMESTAMPTZ
);
CREATE INDEX statement_notes_key_idx ON statement_notes (statement_key) WHERE removed_at IS NULL;

-- A change to a topic's shape, proposed from the authoring app (D10). The
-- change itself is made in a local session; this is the request.
CREATE TABLE shape_proposals (
    id          BIGSERIAL   PRIMARY KEY,
    topic_id    BIGINT      NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
    body        TEXT        NOT NULL CHECK (btrim(body) <> ''),
    filed_by    TEXT        NOT NULL,
    status      TEXT        NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'closed')),
    closed_by   TEXT        NOT NULL DEFAULT '',
    closed_at   TIMESTAMPTZ,
    close_note  TEXT        NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX shape_proposals_open_idx ON shape_proposals (topic_id) WHERE status = 'open';

-- A topic whose three pilot pages a person has read (D11). Until a topic has
-- a row here, a run may claim only its pilot states. Written from the
-- authoring app, by a person.
CREATE TABLE topic_pilots (
    topic_id   BIGINT      PRIMARY KEY REFERENCES topics(id) ON DELETE CASCADE,
    passed_by  TEXT        NOT NULL,
    passed_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- One agent of a run: its job and the one page it may work (D12). A command
-- reads the job from the token, so a fixer cannot bring a new source, record
-- a page as stuck, or stamp what it wrote. Only the hash is stored.
CREATE TABLE page_agents (
    token_hash   TEXT        PRIMARY KEY,
    session      TEXT        NOT NULL,
    role         TEXT        NOT NULL CHECK (role IN ('fixer', 'research', 'reader')),
    playbook_id  BIGINT      NOT NULL REFERENCES playbooks(id) ON DELETE CASCADE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
