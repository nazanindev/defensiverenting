-- The opening line of Can't Pay Rent pages waits for a person's approval.
-- A topic's intro lines show on its live pages at once, so the line set in
-- 000123 is taken back until it is approved.
UPDATE topics SET intro_before = '' WHERE slug = 'cant-pay-rent';
