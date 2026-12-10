UPDATE topics SET order_rules = array_replace(order_rules,
    'Each section that answers a must question gives the renter something to do: a step in a statement, or a tip under one. The section on when you can leave needs the step the law sets. A tip is not enough there. Where two searches find the law sets no step, the statement says so.',
    'Each section that answers a must question gives the renter something to do: a step in a statement, or a tip under one. The section on when you can leave needs the step the law sets. A tip is not enough there.')
WHERE slug = 'breaking-lease';
DELETE FROM nolaw_proposals WHERE about = 'step';
ALTER TABLE nolaw_proposals DROP COLUMN about;
DELETE FROM guide_answers WHERE kind = 'no_step';
ALTER TABLE guide_answers DROP CONSTRAINT guide_answers_pkey;
ALTER TABLE guide_answers ADD PRIMARY KEY (jurisdiction_id, concept_id);
ALTER TABLE guide_answers DROP COLUMN kind;
