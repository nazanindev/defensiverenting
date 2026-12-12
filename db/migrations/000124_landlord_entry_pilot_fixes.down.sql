DELETE FROM advice_citations WHERE advice_id IN (SELECT id FROM advice WHERE slug IN ('refuse-entry-risk', 'change-locks-risk'));
DELETE FROM topic_questions WHERE topic_id = (SELECT id FROM topics WHERE slug = 'landlord-entry')
    AND concept_id = (SELECT id FROM concepts WHERE slug = 'records-and-evidence');
UPDATE topics SET intro_before = '', intro_after = '' WHERE slug = 'landlord-entry';
UPDATE advice SET
    lead = 'Changing the locks has a risk.',
    body_md = 'Changing the locks can break your lease, and your landlord can file an eviction case over it. If you are in danger, get safe first. Then talk to [a local tenant rights group or a lawyer](/local-help).'
WHERE slug = 'change-locks-risk';
