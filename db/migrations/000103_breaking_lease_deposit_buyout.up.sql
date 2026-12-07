-- Breaking a lease: the shape gains what the pilot showed it was missing
-- (decided 2026-12-07).
--
-- The loop cut a page down to the topic's caps and took out the buyout
-- statement, because the shape did not name it: anything beyond the three
-- must-answer questions was one of three unnamed extras. The shape now
-- says what the page is for:
--
--   - The deposit after leaving early is a must-answer question, one
--     statement under "After you move out". The detail stays on the
--     deposit pages.
--   - Paying to end the lease (a buyout) and subletting are named extras
--     that are never cut. A page that has one keeps it. A page is not
--     asked to add one: in most states they are lease terms, not law.
--   - A note in the site's voice sits under the deposit statement and
--     says what to do when the money does not come back. It carries no
--     link: it will point to the small claims guide once that topic is
--     published (docs/open-items.md, Topics to add).

INSERT INTO concepts (slug, name, topic_id, question, position, definition)
SELECT v.slug, v.name, t.id, v.q, v.pos, v.def
FROM (VALUES
    ('lease-buyout', 'Paying to end a lease early', 40, 'Can I pay to end my lease early?',
     'An agreement to end a lease early for a payment. Also called a buyout.'),
    ('subletting',   'Subletting',                  50, 'Can someone else take over my lease?',
     'Another person moves in and pays the rent for the rest of your lease.')
) AS v(slug, name, pos, q, def)
JOIN topics t ON t.slug = 'breaking-lease';

INSERT INTO topic_questions (topic_id, concept_id, role, stage, position, answer, never_cut)
SELECT t.id, c.id, v.role, v.stage, v.pos, '', v.never_cut
FROM (VALUES
    ('deduction-itemization', 'must',  'After you move out', 25, false),
    ('lease-buyout',          'extra', '',                   40, true),
    ('subletting',            'extra', '',                   50, true)
) AS v(concept, role, stage, pos, never_cut)
JOIN topics t ON t.slug = 'breaking-lease'
JOIN concepts c ON c.slug = v.concept;

INSERT INTO advice (slug, kind, site_voice, body_md) VALUES (
    'sue-in-small-claims', 'page_note', true,
    'If your landlord does not return what they owe you, you can sue in small claims court to get it back.'
);

INSERT INTO topic_advice (topic_id, advice_id, use)
SELECT t.id, a.id, 'where_it_fits'
FROM topics t, advice a
WHERE t.slug = 'breaking-lease' AND a.slug = 'sue-in-small-claims' AND a.language = 'en';

UPDATE topics SET
    covers = 'What you may still owe. The landlord''s duty to look for a new renter. Leaving over an unlivable home. Giving notice. Paying to end the lease, and subletting. The deposit after leaving early. Special protections (abuse, military).',
    order_rules = ARRAY[
        'The two debt collector statements close After you move out, in the same words on every page. They are not counted in the caps.',
        'The common case leads each section. Abuse and military exits never lead.',
        'How to leave holds steps and no must-answer question: give notice in writing, what the notice says.',
        'The deposit gets one statement: what the landlord may take and when the rest comes back. The rest is on the deposit pages.',
        'A buyout or subletting statement is never cut and does not count as an extra.',
        'A page may also hold the notice steps and one local rule.']
WHERE slug = 'breaking-lease';
