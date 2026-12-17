-- A page on landlord entry is not a page on which locks a home must have.
UPDATE topics SET order_rules = array_replace(order_rules,
    'Your locks answers one question: can the renter change them to keep the landlord out. A law that only helps a renter who faces abuse from another person does not answer it.',
    'Your locks answers one question: can the renter change them to keep the landlord out. One or two statements are enough. A law that only helps a renter who faces abuse from another person does not answer it. A law on which locks the landlord must install or change, or on what a renter can do when the landlord has not, does not answer it. Where the law says the renter may not change a lock, say so and what it means for a renter whose landlord keeps coming in. Leave out the cases where the law lets a renter fix or add a lock for another reason.')
WHERE slug = 'landlord-entry';
