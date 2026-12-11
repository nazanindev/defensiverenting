-- A topic can frame every page's intro: lines before the page's own sentence
-- and paragraphs after it. They are the same on every page of the topic, so
-- they are stored once here and not copied into each page.
ALTER TABLE topics
    ADD COLUMN intro_before TEXT NOT NULL DEFAULT '',
    ADD COLUMN intro_after  TEXT NOT NULL DEFAULT '';

UPDATE topics SET
    intro_before = 'Leaving a lease early is complicated, and the rules change with your reason for leaving. You have options.',
    intro_after  = E'The warnings describe the worst case, so you can plan for it. A lawsuit is your landlord''s choice, not an automatic step. A landlord who sees that you have good records may decide not to sue.\n\nIf it is safe, tell your landlord early and in writing, and keep a copy. Trying to work it out first makes the rest easier, whether or not you end up in court.',
    intro_opens  = 'One or two sentences that say what this page covers in this place. The lines before and after it belong to the topic and are the same on every page.'
WHERE slug = 'breaking-lease';

-- The intro now says the topic is complicated, so the note does not repeat it.
UPDATE advice
SET body_md = 'If you are in danger, leave and get safe first. Otherwise, talk to legal aid as soon as you can, before you move out or stop paying rent.'
WHERE slug = 'breaking-lease-disclaimer';
