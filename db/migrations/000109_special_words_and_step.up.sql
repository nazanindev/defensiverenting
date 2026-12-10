-- Breaking a lease: two rules from the first pass under the new shape
-- (decided 2026-12-10).
--
-- Four statements had to hold every protection a state gives. At 75 words
-- each they dropped what a renter must do to qualify: the doctor's
-- certificate, the proof of lost income. A statement in that section may
-- now run to 110 words.
--
-- The section on when a renter may leave was passing with a tip about
-- taking photos. It needs the step the law sets. The command holds both.
UPDATE topics SET order_rules = array_replace(array_replace(order_rules,
    'Special protections holds four statements at most. Statements on the same protection are merged, and no protection is cut.',
    'Special protections holds four statements at most. Statements on the same protection are merged, and no protection is cut. A statement there may run to 110 words, so it keeps who qualifies, what proof to send and every deadline.'),
    'Each section that answers a must question gives the renter something to do: a step in a statement, or a tip under one.',
    'Each section that answers a must question gives the renter something to do: a step in a statement, or a tip under one. The section on when you can leave needs the step the law sets. A tip is not enough there.')
WHERE slug = 'breaking-lease';
