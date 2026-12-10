-- Where the law lets a renter leave and sets no steps (decided 2026-12-10).
--
-- Some states let a renter move out of an unfit home and say nothing on
-- how: no notice, nothing to send, no time for the landlord. The page says
-- so in the statement, as a fact about the law: "The law does not set a
-- notice you must give or a time you must wait."
--
-- One agent not finding a step is not a finding, so a second, separate
-- search confirms it first, as for "no law found". The record of that is
-- kept here beside the nearest-source records, with its own kind.

ALTER TABLE guide_answers ADD COLUMN kind TEXT NOT NULL DEFAULT 'near' CHECK (kind IN ('near', 'no_step'));
ALTER TABLE guide_answers DROP CONSTRAINT guide_answers_pkey;
ALTER TABLE guide_answers ADD PRIMARY KEY (jurisdiction_id, concept_id, kind);

ALTER TABLE nolaw_proposals ADD COLUMN about TEXT NOT NULL DEFAULT 'law' CHECK (about IN ('law', 'step'));

UPDATE topics SET order_rules = array_replace(order_rules,
    'Each section that answers a must question gives the renter something to do: a step in a statement, or a tip under one. The section on when you can leave needs the step the law sets. A tip is not enough there.',
    'Each section that answers a must question gives the renter something to do: a step in a statement, or a tip under one. The section on when you can leave needs the step the law sets. A tip is not enough there. Where two searches find the law sets no step, the statement says so.')
WHERE slug = 'breaking-lease';
