-- Landlord entry: the optional question on whether a landlord's entry is an
-- offence comes off the topic (decided 2026-12-23).
--
-- Two separate searches of every state and DC found no statute that itself
-- names a landlord's entry as an offence. The nearest cases join an agency
-- rule to a general penalty law, or rest on a court's reading. The note at
-- the top of every page already says that some places make it a criminal
-- law and others do not. No page carries a statement on this question.
DELETE FROM topic_questions WHERE concept_id IN (SELECT id FROM concepts WHERE slug = 'entry-police');
DELETE FROM concepts WHERE slug = 'entry-police'
  AND NOT EXISTS (SELECT 1 FROM statements s WHERE s.concept_id = concepts.id);
