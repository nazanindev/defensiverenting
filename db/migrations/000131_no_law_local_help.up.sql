-- Under the site's statement that two searches found no law, a note sends
-- the renter to local help (decided 2026-12-14). A warning under the
-- statement that already links there stands in for it.
INSERT INTO advice (slug, kind, site_voice, tone, body_md)
SELECT 'no-law-ask-local-help', 'page_note', true, 'info',
       '[A local tenant rights group or a lawyer](/local-help) may know of a rule we did not find.'
WHERE NOT EXISTS (SELECT 1 FROM advice WHERE slug = 'no-law-ask-local-help' AND language = 'en');

-- Every topic with a shape may use it where it fits.
INSERT INTO topic_advice (topic_id, advice_id, use)
SELECT DISTINCT tq.topic_id, a.id, 'where_it_fits'
FROM topic_questions tq, advice a
WHERE a.slug = 'no-law-ask-local-help' AND a.language = 'en'
  AND NOT EXISTS (SELECT 1 FROM topic_advice ta WHERE ta.topic_id = tq.topic_id AND ta.advice_id = a.id);
