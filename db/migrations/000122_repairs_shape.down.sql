DELETE FROM topic_advice WHERE topic_id = (SELECT id FROM topics WHERE slug = 'repairs-and-habitability');
DELETE FROM topic_questions WHERE topic_id = (SELECT id FROM topics WHERE slug = 'repairs-and-habitability');
DELETE FROM playbook_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug IN
    ('no-law-withhold-rent', 'no-law-repair-deduct'));
DELETE FROM advice WHERE slug IN ('no-law-withhold-rent', 'no-law-repair-deduct');
UPDATE topics SET
    stages = ARRAY['What your landlord has to fix', 'Ask in writing', 'Get your home inspected', 'If it is still not fixed', 'Moving out'],
    title_pattern = '', reader = '', intro_opens = '', covers = '', not_here = '{}',
    max_statements = 0, max_words = 0, max_statement_words = 0, max_extras = 0, city_more = 0,
    order_rules = '{}', example_statement = '', section_read = false
WHERE slug = 'repairs-and-habitability';
