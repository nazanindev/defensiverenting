-- The notes on an answer with no law behind it open with a bold lead.
UPDATE advice SET lead = 'No law found.' WHERE slug IN ('no-law-guide-says', 'no-law-legal-aid-says');
UPDATE advice SET lead = 'The sources disagree.' WHERE slug = 'no-law-sources-disagree';
