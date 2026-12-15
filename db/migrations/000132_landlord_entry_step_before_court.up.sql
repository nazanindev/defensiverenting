-- Landlord entry: a step before court leads the section on an entry with
-- no notice (decided 2026-12-14).
--
-- A renter whose landlord came in without notice first needs something
-- they can do today: tell the landlord in writing to follow the rules.
-- Suing, a court order and ending the lease come after it.

UPDATE topics SET order_rules = array_append(order_rules,
    'If your landlord comes in without notice opens with a step the renter can take before court, such as writing to the landlord to ask them to follow the entry rules. Suing, a court order and ending the lease come after it.')
WHERE slug = 'landlord-entry'
  AND NOT ('If your landlord comes in without notice opens with a step the renter can take before court, such as writing to the landlord to ask them to follow the entry rules. Suing, a court order and ending the lease come after it.' = ANY(order_rules));
