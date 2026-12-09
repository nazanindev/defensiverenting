-- When no law answers a question and the state's own guide does
-- (decided 2026-12-09).
--
-- The loop stopped on pages where two searches found no statute and no
-- court ruling on a rented home, and the only answer was in a guide the
-- state itself publishes for renters: a court's self-help booklet, an
-- attorney general's manual. Guidance alone cannot back a legal rule, so
-- the question stayed blank.
--
-- A page may now say what the guide says. The statement names the guide,
-- and a note in the site's voice under it says no law was found. The
-- command allows it only where this record exists: a second, separate
-- search agreed there is no law and named the guide. It is not a "no law
-- found" record. Those stay in coverage_records and never stand beside a
-- cited answer.

CREATE TABLE guide_answers (
    jurisdiction_id BIGINT      NOT NULL REFERENCES jurisdictions(id) ON DELETE CASCADE,
    concept_id      BIGINT      NOT NULL REFERENCES concepts(id) ON DELETE CASCADE,
    -- The guide, its address and the words that answer the question.
    guide           TEXT        NOT NULL CHECK (guide <> ''),
    -- Every place the two searches looked for law.
    searched        TEXT[]      NOT NULL CHECK (cardinality(searched) > 0),
    checked_by      TEXT        NOT NULL,
    checked_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (jurisdiction_id, concept_id)
);

ALTER TABLE nolaw_proposals DROP CONSTRAINT nolaw_proposals_outcome_check;
ALTER TABLE nolaw_proposals ADD CONSTRAINT nolaw_proposals_outcome_check
    CHECK (outcome IN ('', 'filed', 'found', 'guide'));

INSERT INTO advice (slug, kind, site_voice, body_md) VALUES (
    'no-law-guide-says', 'page_note', true,
    'We found no state law or court ruling on this for rented homes. This is what the state''s own guide says.'
);

-- Every topic with a shape may use it where it fits.
INSERT INTO topic_advice (topic_id, advice_id, use)
SELECT DISTINCT tq.topic_id, a.id, 'where_it_fits'
FROM topic_questions tq, advice a
WHERE a.slug = 'no-law-guide-says' AND a.language = 'en';
