-- A statement that rests on a court ruling, with no statute beside it,
-- carries a note that the ruling decided one case (decided 2026-12-14).
-- It is said once on a page, under the first such statement.
INSERT INTO advice (slug, kind, site_voice, tone, body_md)
SELECT 'court-ruling-one-case', 'page_note', true, 'info',
       'A court ruling decides one case. If your case ends up going to court, a judge may decide it differently, because the facts are different.'
WHERE NOT EXISTS (SELECT 1 FROM advice WHERE slug = 'court-ruling-one-case' AND language = 'en');

-- Every topic with a shape may use it where it fits.
INSERT INTO topic_advice (topic_id, advice_id, use)
SELECT DISTINCT tq.topic_id, a.id, 'where_it_fits'
FROM topic_questions tq, advice a
WHERE a.slug = 'court-ruling-one-case' AND a.language = 'en'
  AND NOT EXISTS (SELECT 1 FROM topic_advice ta WHERE ta.topic_id = tq.topic_id AND ta.advice_id = a.id);
