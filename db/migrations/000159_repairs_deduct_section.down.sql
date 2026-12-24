UPDATE playbook_statements ps SET stage = 'If it is still not fixed'
FROM playbooks pb, topics t
WHERE pb.id = ps.playbook_id AND t.id = pb.topic_id
  AND t.slug = 'repairs-and-habitability' AND ps.stage = 'Paying for a repair yourself';

DELETE FROM section_reads r USING playbooks pb, topics t
WHERE pb.id = r.playbook_id AND t.id = pb.topic_id
  AND t.slug = 'repairs-and-habitability' AND r.stage = 'Paying for a repair yourself';

UPDATE topics SET
    stages = array_remove(stages, 'Paying for a repair yourself'),
    order_rules = array_replace(
        array_remove(order_rules, 'Paying for a repair yourself is the last section. It shows only where the law lets the renter pay for a repair and take it off the rent. It holds the notice, the wait, the cost limit and how often, in 2 statements at most. Its first statement carries the section''s own warning.'),
        'If it is still not fixed goes from least to most risk: an inspection, then holding back rent, suing for repairs, retaliation, and moving out last. Where no law was found on paying for a repair and taking it off the rent, the one statement that says so sits here too.',
        'If it is still not fixed goes from least to most risk: an inspection, then holding back rent, repair and deduct, suing for repairs, retaliation, and moving out last.')
WHERE slug = 'repairs-and-habitability';

DELETE FROM playbook_advice pa USING advice a WHERE a.id = pa.advice_id AND a.slug = 'repair-deduct-risk-evict';
DELETE FROM topic_advice ta USING advice a WHERE a.id = ta.advice_id AND a.slug = 'repair-deduct-risk-evict';
DELETE FROM advice WHERE slug = 'repair-deduct-risk-evict';
