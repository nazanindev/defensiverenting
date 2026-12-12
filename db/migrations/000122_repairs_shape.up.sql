-- Repairs: the topic's shape (ADR-036 D4), agreed 2026-12-11.
--
-- The 62 pages had five headings. Three of them held one statement or none
-- on most pages: "Ask in writing", "Get your home inspected" and "Moving
-- out". Half of every page sat under "If it is still not fixed". The topic
-- now has three headings, in the order a renter lives it: learn what the
-- landlord must fix, ask in writing, act if it is still not fixed. An
-- inspection and moving out are things a renter does only when the
-- landlord has not fixed the problem, so they are options in the last
-- section, ordered from least to most risk.
--
-- Holding back rent and repair and deduct are questions every page
-- answers. About 15 pages said nothing on them. A wrong guess there can
-- get a renter evicted, so a page says what the law gives, or says that
-- two searches found no law.
--
-- No statement is changed here. A statement under a heading the topic no
-- longer has keeps that heading on its live page until a draft is
-- published: the loop moves it, page by page.

-- ---- 1. Title and scope, 3. Size and order ------------------------------------

UPDATE topics SET
    stages = ARRAY[
        'What your landlord has to fix',
        'Ask in writing',
        'If it is still not fixed'],
    title_pattern = 'Landlord Won''t Make Repairs in {Place}: What Can I Do?',
    reader        = 'A renter whose landlord has not fixed a problem in the home.',
    intro_opens   = 'One or two sentences that say what this page covers in this place. The lines before and after it belong to the topic and are the same on every page.',
    covers        = 'What the landlord must keep working. Asking for repairs in writing. Calling an inspector. Holding back rent. Repair and deduct. Suing for repairs. Retaliation. Moving out over an unlivable home.',
    not_here      = ARRAY[
        'Heat and air conditioning temperatures and seasons go to Heat Not Working.',
        'The rules for leaving over an unlivable home go to Breaking a Lease. This page says only that it is an option.',
        'Utilities that are shut off go to Utility Shutoff.'],
    max_statements      = 12,
    max_words           = 650,
    max_statement_words = 75,
    max_extras          = 5,
    city_more           = 2,
    order_rules   = ARRAY[
        'What your landlord has to fix leads with the duty, then one list of what must work. That list may run to 110 words, and the words past 75 are not counted against the page.',
        'A general line that heat must work stays in the list. Temperatures and seasons are on the heat page.',
        'Ask in writing holds the request, the time the law gives the landlord to fix it, and keeping a record.',
        'If it is still not fixed goes from least to most risk: an inspection, then holding back rent, repair and deduct, suing for repairs, retaliation, and moving out last.',
        'Moving out gets one statement: that leaving is an option where the law allows it. The rest is on the Breaking a Lease page.',
        'The common case leads each section. Rules for one kind of home or one kind of problem come last or are cut.',
        'A statement on retaliation is never cut and does not count as an extra.',
        'Each section gives the renter something to do: a step in a statement, or a tip under one.',
        'A page may also hold one local rule.'],
    example_statement = 'Tell your landlord about the problem in writing. The law gives your landlord 14 days after they get your notice to fix it.',
    section_read = true
WHERE slug = 'repairs-and-habitability';

-- ---- 4. Must-answer questions, and the extras of part 3 -----------------------

INSERT INTO topic_questions (topic_id, concept_id, role, stage, position, answer, never_cut)
SELECT t.id, c.id, v.role, v.stage, v.pos, '', v.never_cut
FROM (VALUES
    ('habitability-standard',     'must',  'What your landlord has to fix', 10,  false),
    ('repair-request-in-writing', 'must',  'Ask in writing',                20,  false),
    ('rent-withholding',          'must',  'If it is still not fixed',      30,  false),
    ('repair-and-deduct',         'must',  'If it is still not fixed',      40,  false),
    ('retaliation-protection',    'extra', '',                              110, true),
    ('code-inspection',           'extra', '',                              120, false),
    ('repair-lawsuit',            'extra', '',                              130, false),
    ('constructive-eviction',     'extra', '',                              140, false),
    ('repair-deadline',           'extra', '',                              150, false),
    ('mold',                      'extra', '',                              160, false),
    ('pests-bed-bugs',            'extra', '',                              170, false),
    ('lead-paint',                'extra', '',                              180, false),
    ('smoke-co-detectors',        'extra', '',                              190, false)
) AS v(concept, role, stage, pos, never_cut)
JOIN topics t ON t.slug = 'repairs-and-habitability'
JOIN concepts c ON c.slug = v.concept;

-- ---- 2. Tips and warning notes ------------------------------------------------

-- The two "no law found" notes are the site's own, like the others. They
-- state no consequence: the eviction risk of holding back rent is the
-- warning withhold-risk-evict, which needs a source.
INSERT INTO advice (slug, kind, site_voice, lead, tone, body_md) VALUES
    ('no-law-withhold-rent', 'page_note', true, 'No law found.', 'info',
     'Our research did not find a law that lets you stop paying rent until repairs are made. That does not mean you can, and it does not mean you cannot. Ask [a local tenant rights group or a lawyer](/local-help) before you hold back any rent.'),
    ('no-law-repair-deduct', 'page_note', true, 'No law found.', 'info',
     'Our research did not find a law that lets you pay for a repair and take the cost off your rent. That does not mean you can, and it does not mean you cannot. Ask [a local tenant rights group or a lawyer](/local-help) before you pay less than your full rent.');

INSERT INTO topic_advice (topic_id, advice_id, use)
SELECT t.id, a.id, v.use
FROM (VALUES
    ('photos-of-the-problem',    'every_page'),
    ('keep-a-record',            'every_page'),
    ('withhold-risk-evict',      'where_it_fits'),
    ('private-inspector',        'where_it_fits'),
    ('inspector-may-condemn',    'where_it_fits'),
    ('leave-repairs-sue-rent',   'where_it_fits'),
    ('leave-risk-owe',           'where_it_fits'),
    ('leave-owe-short',          'where_it_fits'),
    ('leave-court-may-disagree', 'where_it_fits'),
    ('award-win-and-pays',       'where_it_fits'),
    ('write-down-the-problem',   'where_it_fits'),
    ('answer-court-papers',      'where_it_fits'),
    ('no-law-withhold-rent',     'where_it_fits'),
    ('no-law-repair-deduct',     'where_it_fits'),
    ('no-law-guide-says',        'where_it_fits'),
    ('no-law-legal-aid-says',    'where_it_fits'),
    ('no-law-sources-disagree',  'where_it_fits')
) AS v(advice, use)
JOIN topics t ON t.slug = 'repairs-and-habitability'
JOIN advice a ON a.slug = v.advice AND a.language = 'en';

-- Every row above found its concept and its note, and a must question sits
-- under a stage its topic has.
DO $$
DECLARE bad TEXT; n INT;
BEGIN
    SELECT count(*) INTO n FROM topic_questions q JOIN topics t ON t.id = q.topic_id WHERE t.slug = 'repairs-and-habitability';
    IF n <> 13 THEN RAISE EXCEPTION 'repairs-and-habitability has % questions, expected 13', n; END IF;
    SELECT count(*) INTO n FROM topic_advice ta JOIN topics t ON t.id = ta.topic_id WHERE t.slug = 'repairs-and-habitability';
    IF n <> 17 THEN RAISE EXCEPTION 'repairs-and-habitability uses % notes, expected 17', n; END IF;
    SELECT string_agg(t.slug || ': ' || q.stage, '; ') INTO bad
    FROM topic_questions q JOIN topics t ON t.id = q.topic_id
    WHERE q.role = 'must' AND NOT q.stage = ANY (t.stages);
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'must-answer question under a stage the topic does not have: %', bad;
    END IF;
END $$;
