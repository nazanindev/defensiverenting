-- Landlord entry: an optional statement where a law of the place says that
-- a landlord's entry is an offence (decided 2026-12-23).
--
-- 000152 took the police question off the topic: most places have no law
-- on the point, and the site does not read a general trespass law for the
-- renter. Where a statute or ordinance itself says that a landlord who
-- comes into a rented home without permission commits an offence, the page
-- may say so. No page has to answer it, and a page says nothing where no
-- such law is found. Its first statement sits outside the page's caps.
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
