UPDATE topics SET order_rules = array_remove(order_rules,
    'If your landlord comes in without notice opens with a step the renter can take before court, such as writing to the landlord to ask them to follow the entry rules. Suing, a court order and ending the lease come after it.')
WHERE slug = 'landlord-entry';
