-- A page where two searches found no law for two or more of the questions
-- its topic must answer says so once at the top (decided 2026-12-15). The
-- note carries the link to local help for the whole page. Landlord entry
-- is the first topic to use it; its words name that topic.
INSERT INTO advice (slug, kind, site_voice, tone, body_md)
SELECT 'thin-law', 'page_note', true, 'info',
       'State law here says little about when a landlord can come in. This page tells you what the law does cover and where we looked and found nothing. Where the law says nothing, your lease is the main set of rules. [A local tenant rights group or a lawyer](/local-help) may know of a rule we did not find.'
WHERE NOT EXISTS (SELECT 1 FROM advice WHERE slug = 'thin-law' AND language = 'en');

INSERT INTO topic_advice (topic_id, advice_id, use)
SELECT t.id, a.id, 'where_it_fits'
FROM topics t, advice a
WHERE t.slug = 'landlord-entry' AND a.slug = 'thin-law' AND a.language = 'en'
  AND NOT EXISTS (SELECT 1 FROM topic_advice ta WHERE ta.topic_id = t.id AND ta.advice_id = a.id);
