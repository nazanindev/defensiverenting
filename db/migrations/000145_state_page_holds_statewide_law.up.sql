-- A state page gives only what holds across the state (decided 2026-12-17):
-- a renter elsewhere in the state takes a city's rule as theirs. And a place
-- with no law on the notice question gets a short page.
UPDATE topics SET order_rules = array_replace(order_rules,
    'A statement on what record to keep (write to the landlord, keep a log) is never cut and does not count as an extra. A page may also hold one statement on retaliation, one on harassment or quiet enjoyment, and one local rule.',
    'A statement on what record to keep (write to the landlord, keep a log) is never cut and does not count as an extra. A page may also hold one statement on retaliation and one on harassment or quiet enjoyment. A page for a city may hold one local rule. A page for a state gives only what holds across the state: the rule of one city or county goes on that city''s page, even with the city named.')
WHERE slug = 'landlord-entry';

UPDATE topics SET order_rules = array_append(order_rules,
    'Where no statute, regulation or ordinance answers the notice question, the page is short: 8 statements at most, one for each must question and at most two more. A court ruling is on it only when it is about a landlord coming into a home the renter lived in, is the majority opinion of an appeals court, states a rule that can be quoted, and gives the renter something to use. At most two rulings, each used once.')
WHERE slug = 'landlord-entry'
  AND NOT ('Where no statute, regulation or ordinance answers the notice question, the page is short: 8 statements at most, one for each must question and at most two more. A court ruling is on it only when it is about a landlord coming into a home the renter lived in, is the majority opinion of an appeals court, states a rule that can be quoted, and gives the renter something to use. At most two rulings, each used once.' = ANY(order_rules));
