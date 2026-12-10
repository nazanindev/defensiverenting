DELETE FROM playbook_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug = 'owe-court-decides');
DELETE FROM topic_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug = 'owe-court-decides');
DELETE FROM advice WHERE slug = 'owe-court-decides';
UPDATE topics SET order_rules = array_remove(array_remove(order_rules,
    'Special protections holds four statements at most. Statements on the same protection are merged, and no protection is cut.'),
    'Each section that answers a must question gives the renter something to do: a step in a statement, or a tip under one.')
WHERE slug = 'breaking-lease';
