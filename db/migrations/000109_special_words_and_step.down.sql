UPDATE topics SET order_rules = array_replace(array_replace(order_rules,
    'Special protections holds four statements at most. Statements on the same protection are merged, and no protection is cut. A statement there may run to 110 words, so it keeps who qualifies, what proof to send and every deadline.',
    'Special protections holds four statements at most. Statements on the same protection are merged, and no protection is cut.'),
    'Each section that answers a must question gives the renter something to do: a step in a statement, or a tip under one. The section on when you can leave needs the step the law sets. A tip is not enough there.',
    'Each section that answers a must question gives the renter something to do: a step in a statement, or a tip under one.')
WHERE slug = 'breaking-lease';
