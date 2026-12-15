-- Landlord entry: a first step that needs no law (decided 2026-12-15).
-- Where a state sets no notice rule and no step before court, the renter
-- can still ask the landlord in writing for notice. It is ordinary good
-- sense, not a legal claim, so it is a tip in the site's voice.
INSERT INTO advice (slug, kind, site_voice, body_md)
SELECT 'ask-notice-in-writing', 'tip', true,
       'You can ask your landlord in writing to tell you before they come in. Say how much notice you want. Send it by text or email so you have a copy.'
WHERE NOT EXISTS (SELECT 1 FROM advice WHERE slug = 'ask-notice-in-writing' AND language = 'en');

INSERT INTO topic_advice (topic_id, advice_id, use)
SELECT t.id, a.id, 'where_it_fits'
FROM topics t, advice a
WHERE t.slug = 'landlord-entry' AND a.slug = 'ask-notice-in-writing' AND a.language = 'en'
  AND NOT EXISTS (SELECT 1 FROM topic_advice ta WHERE ta.topic_id = t.id AND ta.advice_id = a.id);
