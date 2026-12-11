UPDATE advice
SET body_md = 'Breaking a lease early is legally complicated. If you are in danger, leave and get safe first. Otherwise, talk to legal aid as soon as you can, before you move out or stop paying rent.'
WHERE slug = 'breaking-lease-disclaimer';

UPDATE topics SET
    intro_opens = 'The common case: "If you leave early without a legal reason, you can owe rent." Then the real path in one or two sentences.'
WHERE slug = 'breaking-lease';

ALTER TABLE topics
    DROP COLUMN intro_before,
    DROP COLUMN intro_after;
