-- When no law answers a question and a legal aid group does
-- (decided 2026-12-10).
--
-- A page may already answer a must question from a legal aid group's
-- guide alone. A nonprofit cannot carry a legal rule, so the check failed
-- and the page stopped, though two searches would find no law to put in
-- its place. Removing the statement would take a useful answer from the
-- renter.
--
-- The statement may now stay, with a note in the site's voice under it
-- that no law was found and that this is what legal aid says. The command
-- allows it only where two separate searches found no law, the same guard
-- as the note for a state's own guide.

INSERT INTO advice (slug, kind, site_voice, body_md) VALUES (
    'no-law-legal-aid-says', 'page_note', true,
    'We found no state law or court ruling on this for rented homes. This is what a legal aid group in the state says. It is not the law. Ask [a local tenant rights group or a lawyer](/local-help) about your situation.'
);

-- Every topic with a shape may use it where it fits.
INSERT INTO topic_advice (topic_id, advice_id, use)
SELECT DISTINCT tq.topic_id, a.id, 'where_it_fits'
FROM topic_questions tq, advice a
WHERE a.slug = 'no-law-legal-aid-says' AND a.language = 'en';
