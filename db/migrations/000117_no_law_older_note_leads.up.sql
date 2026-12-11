-- The two older no-law notes get the same bold lead as the newer ones.
UPDATE advice SET lead = 'No law found.' WHERE slug IN ('no-law-unsafe-home', 'no-law-new-renter');
