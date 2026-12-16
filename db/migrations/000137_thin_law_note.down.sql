DELETE FROM playbook_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug = 'thin-law');
DELETE FROM topic_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug = 'thin-law');
DELETE FROM advice WHERE slug = 'thin-law';
