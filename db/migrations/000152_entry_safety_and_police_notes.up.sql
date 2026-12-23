-- Landlord entry: two notes take the place of the police question (decided
-- 2026-12-23, after a pilot on three states).
--
-- 000151 added a question each page would answer from the law: is it a
-- crime when a landlord comes in without permission. The pilot found that
-- the best answers rest on an attorney general's reading of a general
-- trespass law, not on a law that names landlords. Saying whether an entry
-- is a crime in a place is not this site's place. No statement was stored
-- on the question, and it comes off the topic.
--
-- Two notes in the site's voice carry what a renter needs instead. They sit
-- in the section on a landlord who comes in without notice, on every page.
-- The safety note comes first, so nothing in front of it argues against a
-- call for help. The note on the police states what is true everywhere and
-- leaves the choice with the renter. The words were approved on 2026-12-23.
DELETE FROM topic_questions WHERE concept_id IN (SELECT id FROM concepts WHERE slug = 'entry-police');
DELETE FROM concepts WHERE slug = 'entry-police'
  AND NOT EXISTS (SELECT 1 FROM statements s WHERE s.concept_id = concepts.id);

INSERT INTO advice (slug, kind, site_voice, tone, body_md)
SELECT v.slug, 'page_note', true, 'info', v.body
FROM (VALUES
    ('landlord-scares-you',
     'If your landlord scares or threatens you, your safety comes first. You can leave, ask someone to stay with you, or call 911. You decide which.'),
    ('police-may-not-act',
     'In some places a landlord who comes in without permission is breaking a criminal law. In other places they are not. So if you call the police, they may not be able to do anything about it. The steps on this page are a better place to start.')
) AS v(slug, body)
WHERE NOT EXISTS (SELECT 1 FROM advice a WHERE a.slug = v.slug AND a.language = 'en');

INSERT INTO topic_advice (topic_id, advice_id, use)
SELECT t.id, a.id, 'every_page'
FROM topics t, advice a
WHERE t.slug = 'landlord-entry' AND a.slug IN ('landlord-scares-you', 'police-may-not-act') AND a.language = 'en'
  AND NOT EXISTS (SELECT 1 FROM topic_advice ta WHERE ta.topic_id = t.id AND ta.advice_id = a.id);
