-- The section on a landlord who comes in without notice opens with a step
-- before court (writing to the landlord). It must also say where the road
-- ends: court, or moving out (decided 2026-12-20). Where the law of a place
-- gives a court remedy, a statement says so from its source. Where no law
-- does, the site cannot say what a court will do, so this note sits under
-- the first step. The words were approved on 2026-12-20.
INSERT INTO advice (slug, kind, site_voice, tone, body_md)
SELECT 'court-or-move-out', 'page_note', true, 'info',
       'If writing to your landlord does not work, you have two more steps. You can take your landlord to court. Or you can move out. Both are hard, and both have risks. Talk to [a local tenant rights group or a lawyer](/local-help) before you do either.'
WHERE NOT EXISTS (SELECT 1 FROM advice WHERE slug = 'court-or-move-out' AND language = 'en');

INSERT INTO topic_advice (topic_id, advice_id, use)
SELECT t.id, a.id, 'where_it_fits'
FROM topics t, advice a
WHERE t.slug = 'landlord-entry' AND a.slug = 'court-or-move-out' AND a.language = 'en'
  AND NOT EXISTS (SELECT 1 FROM topic_advice ta WHERE ta.topic_id = t.id AND ta.advice_id = a.id);
