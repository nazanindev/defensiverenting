DELETE FROM topic_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug = 'no-law-ask-local-help');
DELETE FROM advice WHERE slug = 'no-law-ask-local-help';
