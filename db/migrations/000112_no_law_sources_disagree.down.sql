DELETE FROM playbook_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug = 'no-law-sources-disagree');
DELETE FROM topic_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug = 'no-law-sources-disagree');
DELETE FROM advice WHERE slug = 'no-law-sources-disagree';
