UPDATE playbook_advice pa SET advice_id = o.id
FROM advice o, advice n
WHERE n.id = pa.advice_id AND n.slug = 'hold-back-rent-risk-evict' AND o.slug = 'withhold-risk-evict';

UPDATE topic_advice ta SET use = 'where_it_fits'
FROM topics t, advice a
WHERE t.id = ta.topic_id AND a.id = ta.advice_id
  AND t.slug = 'repairs-and-habitability' AND a.slug = 'withhold-risk-evict';

DELETE FROM topic_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug = 'hold-back-rent-risk-evict');
DELETE FROM advice WHERE slug = 'hold-back-rent-risk-evict';

UPDATE advice SET
    body_md = 'Your landlord can treat the amount you took off as unpaid rent and file for eviction. If you missed one step the law sets (the notice, the wait or the cost limit), the judge can rule for your landlord. Then you can owe the rent and court costs and have to move out. You also may not get back what you paid for the repair. Keep every receipt, follow each step exactly, and talk to a lawyer or legal aid before you spend any money.'
WHERE slug = 'repair-deduct-risk-evict';
