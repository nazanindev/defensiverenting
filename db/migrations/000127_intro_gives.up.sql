-- A page's own intro lines can give the number of days from one of its
-- statements. The topic names the question (a concept slug). The audit then
-- holds the intro to that statement: it gives that number and no other.
ALTER TABLE topics ADD COLUMN IF NOT EXISTS intro_gives TEXT NOT NULL DEFAULT '';

-- Can't Pay Rent (decided 2026-12-12): where the law makes the landlord
-- wait before filing an eviction case, the page says how long in its intro.
UPDATE topics SET
    intro_gives = 'late-rent-notice',
    intro_opens = 'One or two sentences. First, where the page''s statement on the notice before court gives a number of days: how long the landlord must wait before filing an eviction case. Then what this page covers in this place. The lines before and after belong to the topic and are the same on every page.'
WHERE slug = 'cant-pay-rent';
