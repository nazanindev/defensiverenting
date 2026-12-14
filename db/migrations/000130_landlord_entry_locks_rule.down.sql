UPDATE topics SET order_rules = array_replace(order_rules,
    'Your locks answers one question: can the renter change them to keep the landlord out. A law that only helps a renter who faces abuse from another person does not answer it.',
    'Your locks answers one question: can the renter change them. A lock change the law gives to a renter who faces abuse is part of that answer.')
WHERE slug = 'landlord-entry';
