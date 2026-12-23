DELETE FROM topic_questions WHERE concept_id IN (SELECT id FROM concepts WHERE slug = 'entry-police');
DELETE FROM concepts WHERE slug = 'entry-police'
  AND NOT EXISTS (SELECT 1 FROM statements s WHERE s.concept_id = concepts.id);
