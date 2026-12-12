DELETE FROM topic_advice WHERE topic_id = (SELECT id FROM topics WHERE slug = 'landlord-entry');
DELETE FROM topic_questions WHERE topic_id = (SELECT id FROM topics WHERE slug = 'landlord-entry');
DELETE FROM playbook_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug IN
    ('refuse-entry-risk', 'change-locks-risk', 'entry-log', 'lease-entry-rules', 'no-law-entry-notice', 'no-law-locks'));
DELETE FROM advice WHERE slug IN
    ('refuse-entry-risk', 'change-locks-risk', 'entry-log', 'lease-entry-rules', 'no-law-entry-notice', 'no-law-locks');
UPDATE topics SET
    stages = ARRAY['When your landlord can come in', 'Your locks', 'If your landlord comes in without notice'],
    title_pattern = '', reader = '', intro_opens = '', covers = '', not_here = '{}',
    max_statements = 0, max_words = 0, max_statement_words = 0, max_extras = 0, city_more = 0,
    order_rules = '{}', example_statement = '', section_read = false
WHERE slug = 'landlord-entry';
