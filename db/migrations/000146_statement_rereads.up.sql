-- A draft that revises a live page shares most of its statements with it.
-- Their approvals stay on the live page, so the loop cannot drop them. This
-- records, for one draft, that a statement approved under older reader rules
-- is to be read again, and when the reader did (decided 2026-12-18).
CREATE TABLE IF NOT EXISTS statement_rereads (
    playbook_id  BIGINT      NOT NULL REFERENCES playbooks(id) ON DELETE CASCADE,
    statement_id BIGINT      NOT NULL REFERENCES statements(id) ON DELETE CASCADE,
    asked_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    read_at      TIMESTAMPTZ,
    read_by      TEXT        NOT NULL DEFAULT '',
    PRIMARY KEY (playbook_id, statement_id)
);
