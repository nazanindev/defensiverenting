-- Landlord entry: the rule for "Your locks" (decided 2026-12-13).
--
-- The section answers one question: can the renter change the locks to keep
-- the landlord out. A law that helps a renter who faces abuse from another
-- person (a lock change the landlord must make, a right to move out) does
-- not answer it, and the shape no longer says it does.

UPDATE topics SET order_rules = array_replace(order_rules,
    'Your locks answers one question: can the renter change them. A lock change the law gives to a renter who faces abuse is part of that answer.',
    'Your locks answers one question: can the renter change them to keep the landlord out. A law that only helps a renter who faces abuse from another person does not answer it.')
WHERE slug = 'landlord-entry';
