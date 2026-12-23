-- The question from 000151 is not put back.
DELETE FROM topic_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug IN ('landlord-scares-you', 'police-may-not-act'));
DELETE FROM advice WHERE slug IN ('landlord-scares-you', 'police-may-not-act')
  AND NOT EXISTS (SELECT 1 FROM playbook_advice pa WHERE pa.advice_id = advice.id);
