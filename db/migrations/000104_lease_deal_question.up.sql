-- Breaking a lease: the buyout question is widened to any deal with the
-- landlord to end the lease early (decided 2026-12-08).
--
-- "Can I pay to end my lease early?" was too narrow. A page may describe
-- an agreed end date with a written yes and no payment at all. That is
-- the same question to a renter: can I make a deal to get out. Paying is
-- one kind of deal. The slug stays lease-buyout; renters never see it.

UPDATE concepts SET
    name = 'A deal to end a lease early',
    question = 'Can I make a deal with my landlord to end my lease early?',
    definition = 'An agreement with your landlord to end a lease early. It may include a payment, which is also called a buyout.'
WHERE slug = 'lease-buyout';

UPDATE topics SET
    covers = replace(covers, 'Paying to end the lease, and subletting.', 'A deal with the landlord to end the lease early, and subletting.'),
    order_rules = array_replace(order_rules,
        'A buyout or subletting statement is never cut and does not count as an extra.',
        'A statement on a deal to end the lease early (a buyout) or on subletting is never cut and does not count as an extra.')
WHERE slug = 'breaking-lease';
