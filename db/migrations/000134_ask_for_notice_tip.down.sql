DELETE FROM topic_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug = 'ask-notice-in-writing');
DELETE FROM advice WHERE slug = 'ask-notice-in-writing';
