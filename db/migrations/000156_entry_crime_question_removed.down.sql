INSERT INTO concepts (slug, name, topic_id, question, position, definition)
SELECT 'entry-police', 'A landlord''s entry as an offence', t.id,
       'Is it against the law for my landlord to come in without permission?', 90,
       'A law that makes it an offence for a landlord to come into a rented home without permission.'
FROM topics t
WHERE t.slug = 'landlord-entry'
  AND NOT EXISTS (SELECT 1 FROM concepts WHERE slug = 'entry-police');

INSERT INTO topic_questions (topic_id, concept_id, role, stage, position, answer, never_cut)
SELECT t.id, c.id, 'extra', '', 110, '', true
FROM topics t, concepts c
WHERE t.slug = 'landlord-entry' AND c.slug = 'entry-police'
  AND NOT EXISTS (SELECT 1 FROM topic_questions q WHERE q.topic_id = t.id AND q.concept_id = c.id);
