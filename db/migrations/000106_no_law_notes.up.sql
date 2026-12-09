-- What a page says when no law answers a question directly
-- (decided 2026-12-09).
--
-- A page was silent on a question when two searches found no law for it.
-- A renter could not tell "the law is silent" from "the page forgot". The
-- page now carries a note in the site's voice that names the question,
-- says no law was found, says that does not settle it, and says who to
-- ask. One note per question, so each can be specific.
--
-- Where it sits: under the statement on what the law does give, when the
-- page has one. At the top of the page when it does not.
--
-- A ruling on a business lease is not put on a renter's page, whatever its
-- words. This site is about renters' homes.
--
-- The note under a statement that rests on the state's own guide (000105)
-- takes the same ending.

INSERT INTO advice (slug, kind, site_voice, body_md) VALUES
    ('no-law-unsafe-home', 'page_note', true,
     'Our research did not find a law that says you can end your lease because your home is unsafe. That does not mean you cannot. Ask a local tenant rights group or a lawyer about your situation.'),
    ('no-law-new-renter', 'page_note', true,
     'Our research did not find a law that says your landlord must look for a new renter. That does not mean they do not have to. Ask a local tenant rights group or a lawyer about your situation.');

UPDATE advice SET body_md = 'We found no state law or court ruling on this for rented homes. This is what the state''s own guide says. Ask a local tenant rights group or a lawyer about your situation.'
WHERE slug = 'no-law-guide-says';

INSERT INTO topic_advice (topic_id, advice_id, use)
SELECT t.id, a.id, 'where_it_fits'
FROM topics t, advice a
WHERE t.slug = 'breaking-lease' AND a.slug IN ('no-law-unsafe-home', 'no-law-new-renter') AND a.language = 'en';
