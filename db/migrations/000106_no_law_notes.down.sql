DELETE FROM playbook_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug IN ('no-law-unsafe-home', 'no-law-new-renter'));
DELETE FROM topic_advice WHERE advice_id IN (SELECT id FROM advice WHERE slug IN ('no-law-unsafe-home', 'no-law-new-renter'));
DELETE FROM advice WHERE slug IN ('no-law-unsafe-home', 'no-law-new-renter');
UPDATE advice SET body_md = 'We found no state law or court ruling on this for rented homes. This is what the state''s own guide says.'
WHERE slug = 'no-law-guide-says';
