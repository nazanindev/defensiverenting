UPDATE concepts SET
    name = 'Paying to end a lease early',
    question = 'Can I pay to end my lease early?',
    definition = 'An agreement to end a lease early for a payment. Also called a buyout.'
WHERE slug = 'lease-buyout';

UPDATE topics SET
    covers = replace(covers, 'A deal with the landlord to end the lease early, and subletting.', 'Paying to end the lease, and subletting.'),
    order_rules = array_replace(order_rules,
        'A statement on a deal to end the lease early (a buyout) or on subletting is never cut and does not count as an extra.',
        'A buyout or subletting statement is never cut and does not count as an extra.')
WHERE slug = 'breaking-lease';
