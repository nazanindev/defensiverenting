DELETE FROM playbook_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug = 'court-or-move-out');
DELETE FROM topic_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug = 'court-or-move-out');
DELETE FROM advice WHERE slug = 'court-or-move-out';
