-- The watcher for the four states whose code only a person can read
-- (ADR-038). Nothing can watch the code itself, so the weekly run reads
-- each legislature's own list of new acts and notes every act that names a
-- code section one of our pages cites. A quote read before such an act
-- waits for a person's read again.
CREATE TABLE code_changes (
    id         BIGSERIAL   PRIMARY KEY,
    code_url   TEXT        NOT NULL,   -- the state's code page, as sources.url has it
    section    TEXT        NOT NULL,   -- 66-28-507
    act        TEXT        NOT NULL,   -- Public Chapter 606, Act 1020, SB 2461, HB 404
    act_url    TEXT        NOT NULL,
    -- When the watcher first saw the act. NULL for an act that was already
    -- there on the first run for the state: seen, and never held against a
    -- quote.
    found_at   TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (code_url, section, act)
);

-- Where the watcher stands for each state: when it last read the list, how
-- far it got, and why the last try failed, if it did.
CREATE TABLE code_watch (
    code_url   TEXT        PRIMARY KEY,
    checked_at TIMESTAMPTZ,
    note       TEXT        NOT NULL DEFAULT '',
    seen       TEXT[]      NOT NULL DEFAULT '{}'
);
