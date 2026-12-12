-- Can't Pay Rent: the topic's shape (ADR-036 D4), agreed 2026-12-12.
--
-- The page is for a renter who cannot pay, or is already behind, and has no
-- court papers yet. The 60 drafts answered rent help on 49 pages and late
-- fees on 36, and the grace period, paying part of the rent and the notice
-- before court on fewer than half. Those five are now questions every page
-- answers, or says that two searches found no law.
--
-- The drafts also held other topics' law: lockouts and shutoffs on 14
-- pages, court steps and money a court orders on about 25. Those statements
-- leave this topic's pages as to-dos, page by page, after a read. The last
-- section answers one question, how much notice comes before court, and
-- sends the renter to the Eviction page. Paying to stop a case is answered
-- there and not here.
--
-- Every page opens by saying that unpaid rent can lead to an eviction case.
-- It is the topic's own line in the intro, not a warning box. Whether it
-- stays there or becomes a warning is decided when the pilot pages are read.

-- ---- 1. Title and scope, 3. Size and order ------------------------------------

UPDATE topics SET
    title_pattern = 'Can''t Pay Rent in {Place}: What Are My Options?',
    reader        = 'A renter who cannot pay the rent, or is already behind, and has no court papers yet.',
    intro_opens   = 'One or two sentences that say what this page covers in this place. The lines before and after it belong to the topic and are the same on every page.',
    intro_before  = 'If you do not pay your rent, your landlord can file an eviction case. The sooner you act, the more choices you have.',
    covers        = 'When rent counts as late. Late fees. Paying part of the rent. Asking the landlord for a payment plan. Where to get help paying rent. How much notice the landlord must give before going to court.',
    not_here      = ARRAY[
        'Court papers, the hearing and paying to stop a case go to Eviction. This page gives only the notice before court.',
        'Lockouts, shutoffs and taking a renter''s things go to Locked Out.',
        'Rent still owed after moving out goes to Move-Out Bill.'],
    max_statements      = 12,
    max_words           = 650,
    max_statement_words = 75,
    max_extras          = 5,
    city_more           = 2,
    order_rules   = ARRAY[
        'What the law says follows the order a late payment happens: when rent counts as late, then the late fee, then paying part of the rent.',
        'The common case leads each section: an ordinary lease with rent due each month. Rules for one kind of home or one kind of renter come last or are cut.',
        'Talk to your landlord holds steps and no must-answer question: tell the landlord early, offer a plan with amounts and dates, get it in writing.',
        'Get help paying rent names a program or a phone number a renter can use today. A program that has closed is not named.',
        'If you still cannot pay answers one question: how much notice the landlord must give before going to court. What happens after the notice is on the Eviction page.',
        'Each section gives the renter something to do: a step in a statement, or a tip under one.',
        'A page may also hold one statement on a landlord who will not take the rent, one on receipts, one on mediation, one on free legal help, and one local rule.'],
    example_statement = 'Your landlord cannot charge a late fee until your rent is 5 days late.',
    section_read = true
WHERE slug = 'cant-pay-rent';

-- ---- 4. Must-answer questions, and the extras of part 3 -----------------------

INSERT INTO topic_questions (topic_id, concept_id, role, stage, position, answer, never_cut)
SELECT t.id, c.id, v.role, v.stage, v.pos, v.answer, false
FROM (VALUES
    ('grace-period',             'must',  'What the law says',       10, 'days_where_set'),
    ('late-fees',                'must',  'What the law says',       20, ''),
    ('partial-payments',         'must',  'What the law says',       30, ''),
    ('rent-assistance-programs', 'must',  'Get help paying rent',    40, ''),
    ('late-rent-notice',         'must',  'If you still cannot pay', 50, 'days'),
    ('refused-rent',             'extra', '',                        110, ''),
    ('rent-receipt',             'extra', '',                        120, ''),
    ('mediation',                'extra', '',                        130, ''),
    ('legal-aid',                'extra', '',                        140, ''),
    ('help-lines',               'extra', '',                        150, '')
) AS v(concept, role, stage, pos, answer)
JOIN topics t ON t.slug = 'cant-pay-rent'
JOIN concepts c ON c.slug = v.concept;

-- ---- 2. Tips and warning notes ------------------------------------------------

-- Many states set no grace period and no limit on late fees, and few say
-- what a part payment does. A page there says so in the site's own words.
INSERT INTO advice (slug, kind, site_voice, lead, tone, body_md) VALUES
    ('no-law-grace-period', 'page_note', true, 'No law found.', 'info',
     'Our research did not find a law that gives you extra days to pay before rent counts as late. Your lease may give you some. Read your lease for the due date.'),
    ('no-law-late-fees', 'page_note', true, 'No law found.', 'info',
     'Our research did not find a law that limits how much your landlord can charge when rent is late. That does not mean any fee is allowed. Read your lease for the fee. If it seems too high, ask [a local tenant rights group or a lawyer](/local-help).'),
    ('no-law-part-rent', 'page_note', true, 'No law found.', 'info',
     'Our research did not find a law that says what happens when you pay part of your rent. Your landlord may not have to take it. Before you pay part, ask your landlord to agree in writing to what happens with the rest.');

INSERT INTO topic_advice (topic_id, advice_id, use)
SELECT t.id, a.id, v.use
FROM (VALUES
    ('ask-for-a-receipt',       'every_page'),
    ('plan-in-writing',         'every_page'),
    ('keep-a-record',           'where_it_fits'),
    ('answer-court-papers',     'where_it_fits'),
    ('award-win-and-pays',      'where_it_fits'),
    ('no-law-grace-period',     'where_it_fits'),
    ('no-law-late-fees',        'where_it_fits'),
    ('no-law-part-rent',        'where_it_fits'),
    ('no-law-guide-says',       'where_it_fits'),
    ('no-law-legal-aid-says',   'where_it_fits'),
    ('no-law-sources-disagree', 'where_it_fits')
) AS v(advice, use)
JOIN topics t ON t.slug = 'cant-pay-rent'
JOIN advice a ON a.slug = v.advice AND a.language = 'en';

-- Every row above found its concept and its note, and a must question sits
-- under a stage its topic has.
DO $$
DECLARE bad TEXT; n INT;
BEGIN
    SELECT count(*) INTO n FROM topic_questions q JOIN topics t ON t.id = q.topic_id WHERE t.slug = 'cant-pay-rent';
    IF n <> 10 THEN RAISE EXCEPTION 'cant-pay-rent has % questions, expected 10', n; END IF;
    SELECT count(*) INTO n FROM topic_advice ta JOIN topics t ON t.id = ta.topic_id WHERE t.slug = 'cant-pay-rent';
    IF n <> 11 THEN RAISE EXCEPTION 'cant-pay-rent uses % notes, expected 11', n; END IF;
    SELECT string_agg(t.slug || ': ' || q.stage, '; ') INTO bad
    FROM topic_questions q JOIN topics t ON t.id = q.topic_id
    WHERE q.role = 'must' AND NOT q.stage = ANY (t.stages);
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'must-answer question under a stage the topic does not have: %', bad;
    END IF;
END $$;
