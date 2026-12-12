-- The section read (ADR-037, amended 2026-12-11). After every statement of
-- a page has passed its own read, a reader takes each section as a renter
-- would and says whether it answers the question in its heading. A verdict
-- holds only for the section as it was read: a change to its statements,
-- their order or their notes voids it. A section that passed and has not
-- changed is not read again.
ALTER TABLE topics ADD COLUMN section_read BOOLEAN NOT NULL DEFAULT false;
UPDATE topics SET section_read = true WHERE slug = 'breaking-lease';

CREATE TABLE section_reads (
    id          BIGSERIAL   PRIMARY KEY,
    playbook_id BIGINT      NOT NULL REFERENCES playbooks(id) ON DELETE CASCADE,
    stage       TEXT        NOT NULL CHECK (btrim(stage) <> ''),
    verdict     TEXT        NOT NULL CHECK (verdict IN ('pass', 'fail')),
    reason      TEXT        NOT NULL DEFAULT '',
    -- The section as it was read. See sectionHashSQL in internal/store.
    section_hash TEXT       NOT NULL,
    read_by     TEXT        NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (verdict = 'pass' OR btrim(reason) <> '')
);
CREATE INDEX section_reads_page ON section_reads (playbook_id, created_at);

ALTER TABLE page_agents DROP CONSTRAINT page_agents_role_check;
ALTER TABLE page_agents ADD CONSTRAINT page_agents_role_check
    CHECK (role IN ('fixer', 'research', 'reader', 'checker', 'section'));
