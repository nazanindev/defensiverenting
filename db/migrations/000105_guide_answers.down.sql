DELETE FROM playbook_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug = 'no-law-guide-says');
DELETE FROM topic_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug = 'no-law-guide-says');
DELETE FROM advice WHERE slug = 'no-law-guide-says';
UPDATE nolaw_proposals SET outcome = 'found' WHERE outcome = 'guide';
ALTER TABLE nolaw_proposals DROP CONSTRAINT nolaw_proposals_outcome_check;
ALTER TABLE nolaw_proposals ADD CONSTRAINT nolaw_proposals_outcome_check
    CHECK (outcome IN ('', 'filed', 'found'));
DROP TABLE guide_answers;
