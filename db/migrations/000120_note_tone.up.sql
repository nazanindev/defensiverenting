-- A note has a tone, shown by its colour. Most warnings stay as they are.
-- "severe" is for a step that can cost the renter their home and is hard to
-- undo. "info" is for a note that says how solid an answer is, which is not
-- a warning at all.
ALTER TABLE advice ADD COLUMN tone TEXT NOT NULL DEFAULT ''
    CHECK (tone IN ('', 'severe', 'info'));

UPDATE advice SET tone = 'severe' WHERE slug IN ('inspector-may-condemn', 'withhold-risk-evict');
UPDATE advice SET tone = 'info' WHERE slug IN (
    'no-law-guide-says', 'no-law-legal-aid-says', 'no-law-sources-disagree',
    'no-law-unsafe-home', 'no-law-new-renter');
