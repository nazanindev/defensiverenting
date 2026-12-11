DELETE FROM playbook_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug = 'no-law-legal-aid-says');
DELETE FROM topic_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug = 'no-law-legal-aid-says');
DELETE FROM advice WHERE slug = 'no-law-legal-aid-says';
