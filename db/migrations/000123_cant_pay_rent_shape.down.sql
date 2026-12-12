DELETE FROM topic_advice WHERE topic_id = (SELECT id FROM topics WHERE slug = 'cant-pay-rent');
DELETE FROM topic_questions WHERE topic_id = (SELECT id FROM topics WHERE slug = 'cant-pay-rent');
DELETE FROM playbook_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug IN
    ('no-law-grace-period', 'no-law-late-fees', 'no-law-part-rent'));
DELETE FROM advice WHERE slug IN
    ('no-law-grace-period', 'no-law-late-fees', 'no-law-part-rent');
UPDATE topics SET
    title_pattern = '', reader = '', intro_opens = '', intro_before = '', covers = '', not_here = '{}',
    max_statements = 0, max_words = 0, max_statement_words = 0, max_extras = 0, city_more = 0,
    order_rules = '{}', example_statement = '', section_read = false
WHERE slug = 'cant-pay-rent';
