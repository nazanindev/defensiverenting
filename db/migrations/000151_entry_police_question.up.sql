-- Landlord entry gains a question on the police (decided 2026-12-23).
--
-- Renters ask whether they can call the police when the landlord comes in
-- without permission. The page answers what the law of the place says:
-- whether such an entry is a crime there. Where two searches find no law,
-- the page says so.
--
-- It starts as a named extra that is never cut, for a pilot on three
-- states. Its first statement sits outside the page's caps (outsideCaps in
-- the audit rules), so no page cuts a true statement to make room. It
-- becomes a must-answer question, with its warning note, after a person
-- has read the pilot pages.
INSERT INTO concepts (slug, name, topic_id, question, position, definition)
SELECT 'entry-police', 'Police and a landlord''s entry', t.id,
       'Can I call the police when my landlord comes in without permission?', 90,
       'Whether a landlord who comes into a rented home without permission commits a crime.'
FROM topics t
WHERE t.slug = 'landlord-entry'
  AND NOT EXISTS (SELECT 1 FROM concepts WHERE slug = 'entry-police');

INSERT INTO topic_questions (topic_id, concept_id, role, stage, position, answer, never_cut)
SELECT t.id, c.id, 'extra', '', 110, '', true
FROM topics t, concepts c
WHERE t.slug = 'landlord-entry' AND c.slug = 'entry-police'
  AND NOT EXISTS (SELECT 1 FROM topic_questions q WHERE q.topic_id = t.id AND q.concept_id = c.id);
