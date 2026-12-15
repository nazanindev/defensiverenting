DELETE FROM topic_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug = 'court-ruling-one-case');
DELETE FROM advice WHERE slug = 'court-ruling-one-case';
