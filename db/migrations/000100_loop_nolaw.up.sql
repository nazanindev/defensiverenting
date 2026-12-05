-- "No law found" from the page loop takes two searches (ADR-037 D12): the
-- research agent proposes it with where it looked, and a second agent that
-- was not told the first one's finding searches again. Only then is the
-- coverage record filed.
ALTER TABLE page_agents DROP CONSTRAINT page_agents_role_check;
ALTER TABLE page_agents ADD CONSTRAINT page_agents_role_check
    CHECK (role IN ('fixer', 'research', 'reader', 'checker'));

CREATE TABLE nolaw_proposals (
    id            BIGSERIAL   PRIMARY KEY,
    playbook_id   BIGINT      NOT NULL REFERENCES playbooks(id) ON DELETE CASCADE,
    concept_slug  TEXT        NOT NULL,
    searched      TEXT[]      NOT NULL CHECK (cardinality(searched) > 0),
    proposed_by   TEXT        NOT NULL,          -- token hash of the research agent
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    checked_by    TEXT        NOT NULL DEFAULT '', -- token hash of the second agent
    checked_at    TIMESTAMPTZ,
    outcome       TEXT        NOT NULL DEFAULT '' CHECK (outcome IN ('', 'filed', 'found')),
    check_note    TEXT        NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX nolaw_proposals_open_idx ON nolaw_proposals (playbook_id, concept_slug) WHERE outcome = '';
