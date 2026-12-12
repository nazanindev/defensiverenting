-- Landlord entry: the topic's shape (ADR-036 D4), agreed 2026-12-11.
--
-- The 58 drafts answered the entry rules well and the renter's own steps
-- badly. Fourteen pages said whether a renter can say no. Seventeen said
-- whether a renter can change the locks. Both are steps a renter takes when
-- the entries do not stop, and both can break the lease. They are now
-- questions every page answers, each with a warning that names eviction.
--
-- "Your locks" held lockout law on 44 pages. Lockouts belong to Locked Out.
-- Those statements leave this topic's pages as to-dos, page by page, after
-- a read. "Your locks" now answers one question: can I change them?

-- ---- 1. Title and scope, 3. Size and order ------------------------------------

UPDATE topics SET
    stages = ARRAY[
        'When your landlord can come in',
        'Can you say no',
        'If your landlord comes in without notice',
        'Your locks'],
    title_pattern = 'Landlord Entering Without Notice in {Place}: What Are My Rights?',
    reader        = 'A renter whose landlord came in, or wants to come in, without proper notice.',
    intro_opens   = 'One or two sentences that say what this page covers in this place. The lines before and after it belong to the topic and are the same on every page.',
    covers        = 'How much notice the landlord must give. When the landlord may enter. Emergencies. Saying no to an entry. What to do after an entry that broke the rules. Changing the locks.',
    not_here      = ARRAY[
        'Lockouts, shutoffs and taking a renter''s things go to Locked Out.',
        'Holding back rent goes to Repairs.'],
    max_statements      = 12,
    max_words           = 650,
    max_statement_words = 75,
    max_extras          = 3,
    city_more           = 2,
    order_rules   = ARRAY[
        'Notice leads the first section, then the allowed reasons, then emergencies.',
        'The common case leads each section: an ordinary entry for repairs or a showing. Rules for one kind of home or one kind of entry come last or are cut.',
        'Your locks answers one question: can the renter change them. A lock change the law gives to a renter who faces abuse is part of that answer.',
        'A statement that says the renter may end the lease over illegal entries sits under If your landlord comes in without notice, with the leave warning under it.',
        'Each section gives the renter something to do: a step in a statement, or a tip under one. The warning under the statement on saying no, and the one under the statement on locks, each count as the step.',
        'A page may also hold one statement on retaliation, one on harassment or quiet enjoyment, and one local rule.'],
    example_statement = 'Your landlord must give you 24 hours'' notice in writing before coming in.',
    section_read = true
WHERE slug = 'landlord-entry';

-- ---- 4. Must-answer questions, and the extras of part 3 -----------------------

INSERT INTO topic_questions (topic_id, concept_id, role, stage, position, answer, never_cut)
SELECT t.id, c.id, v.role, v.stage, v.pos, v.answer, false
FROM (VALUES
    ('entry-notice-period',    'must',  'When your landlord can come in',           10, 'days_where_set'),
    ('entry-allowed-reasons',  'must',  'When your landlord can come in',           20, ''),
    ('emergency-entry',        'must',  'When your landlord can come in',           30, ''),
    ('refuse-entry',           'must',  'Can you say no',                           40, ''),
    ('entry-penalties',        'must',  'If your landlord comes in without notice', 50, ''),
    ('lock-change-rules',      'must',  'Your locks',                               60, ''),
    ('retaliation-protection', 'extra', '',                                         110, ''),
    ('quiet-enjoyment',        'extra', '',                                         120, ''),
    ('landlord-harassment',    'extra', '',                                         130, '')
) AS v(concept, role, stage, pos, answer)
JOIN topics t ON t.slug = 'landlord-entry'
JOIN concepts c ON c.slug = v.concept;

-- ---- 2. Tips and warning notes ------------------------------------------------

-- The two warnings state a consequence, so they are not the site's voice:
-- each needs a government or nonprofit quote from the page's place, or a
-- national one, before a page publishes with it. The two tips are plain
-- habits. The two "no law found" notes are the site's own, like the others.
INSERT INTO advice (slug, kind, site_voice, lead, tone, body_md) VALUES
    ('refuse-entry-risk', 'page_note', false, 'Saying no has a risk.', 'severe',
     'If you say no to an entry the law allows, your landlord can say you broke your lease and file an eviction case. If you think an entry is not allowed, say so in writing and keep a copy.'),
    ('change-locks-risk', 'page_note', false, 'Changing the locks has a risk.', 'severe',
     'Changing the locks can break your lease, and your landlord can file an eviction case over it. If you are in danger, get safe first. Then talk to [a local tenant rights group or a lawyer](/local-help).'),
    ('entry-log', 'tip', true, NULL, '',
     'Write down each time your landlord comes in: the date, the time, who came, and whether you got notice. Save every notice, letter, text and email your landlord sends you.'),
    ('lease-entry-rules', 'tip', true, NULL, '',
     'Read your lease. It may say when your landlord can come in and how much notice they must give.'),
    ('no-law-entry-notice', 'page_note', true, 'No law found.', 'info',
     'Our research did not find a law that says how much notice your landlord must give before coming in. That does not mean they can come in at any time. Read your lease, and ask [a local tenant rights group or a lawyer](/local-help) about your situation.'),
    ('no-law-locks', 'page_note', true, 'No law found.', 'info',
     'Our research did not find a law that says whether you can change your locks. That does not mean you can, and it does not mean you cannot. Read your lease, and ask [a local tenant rights group or a lawyer](/local-help) about your situation.');

INSERT INTO topic_advice (topic_id, advice_id, use)
SELECT t.id, a.id, v.use
FROM (VALUES
    ('keep-a-record',            'every_page'),
    ('entry-log',                'every_page'),
    ('lease-entry-rules',        'every_page'),
    ('refuse-entry-risk',        'where_it_fits'),
    ('change-locks-risk',        'where_it_fits'),
    ('award-win-and-pays',       'where_it_fits'),
    ('leave-risk-owe',           'where_it_fits'),
    ('leave-owe-short',          'where_it_fits'),
    ('leave-court-may-disagree', 'where_it_fits'),
    ('answer-court-papers',      'where_it_fits'),
    ('no-law-entry-notice',      'where_it_fits'),
    ('no-law-locks',             'where_it_fits'),
    ('no-law-guide-says',        'where_it_fits'),
    ('no-law-legal-aid-says',    'where_it_fits'),
    ('no-law-sources-disagree',  'where_it_fits'),
    ('withhold-risk-evict',      'never'),
    ('sue-in-small-claims',      'never')
) AS v(advice, use)
JOIN topics t ON t.slug = 'landlord-entry'
JOIN advice a ON a.slug = v.advice AND a.language = 'en';

-- Every row above found its concept and its note, and a must question sits
-- under a stage its topic has.
DO $$
DECLARE bad TEXT; n INT;
BEGIN
    SELECT count(*) INTO n FROM topic_questions q JOIN topics t ON t.id = q.topic_id WHERE t.slug = 'landlord-entry';
    IF n <> 9 THEN RAISE EXCEPTION 'landlord-entry has % questions, expected 9', n; END IF;
    SELECT count(*) INTO n FROM topic_advice ta JOIN topics t ON t.id = ta.topic_id WHERE t.slug = 'landlord-entry';
    IF n <> 17 THEN RAISE EXCEPTION 'landlord-entry uses % notes, expected 17', n; END IF;
    SELECT string_agg(t.slug || ': ' || q.stage, '; ') INTO bad
    FROM topic_questions q JOIN topics t ON t.id = q.topic_id
    WHERE q.role = 'must' AND NOT q.stage = ANY (t.stages);
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'must-answer question under a stage the topic does not have: %', bad;
    END IF;
END $$;
