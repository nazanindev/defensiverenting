-- The small claims note tells the renter to ask in writing before suing.
UPDATE advice
SET body_md = 'If your landlord does not return what they owe you, ask for it in writing first. Say the amount and a date to pay by, and keep a copy. If they still do not pay, you can sue in small claims court to get it back.'
WHERE slug = 'sue-in-small-claims';
