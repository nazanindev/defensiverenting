UPDATE topics SET
    stages = array_replace(stages, 'How to ask your landlord for repairs', 'Ask in writing'),
    order_rules = array_replace(order_rules,
        'How to ask your landlord for repairs opens by telling the renter to ask in writing, whether or not a law says the request must be written. Then it gives the time the law gives the landlord to fix the problem, and keeping a record.',
        'Ask in writing holds the request, the time the law gives the landlord to fix it, and keeping a record.')
WHERE slug = 'repairs-and-habitability';

UPDATE topic_questions tq SET stage = 'Ask in writing'
FROM topics t
WHERE t.id = tq.topic_id AND t.slug = 'repairs-and-habitability' AND tq.stage = 'How to ask your landlord for repairs';

UPDATE playbook_statements ps SET stage = 'Ask in writing'
FROM playbooks pb, topics t
WHERE pb.id = ps.playbook_id AND t.id = pb.topic_id
  AND t.slug = 'repairs-and-habitability' AND pb.status = 'draft' AND ps.stage = 'How to ask your landlord for repairs';

UPDATE section_reads r SET stage = 'Ask in writing'
FROM playbooks pb, topics t
WHERE pb.id = r.playbook_id AND t.id = pb.topic_id
  AND t.slug = 'repairs-and-habitability' AND pb.status = 'draft' AND r.stage = 'How to ask your landlord for repairs';
