UPDATE advice SET body_md = replace(body_md,
    'Ask [a local tenant rights group or a lawyer](/local-help) about your situation.',
    'Ask a local tenant rights group or a lawyer about your situation.')
WHERE slug IN ('no-law-unsafe-home', 'no-law-new-renter', 'no-law-guide-says');
