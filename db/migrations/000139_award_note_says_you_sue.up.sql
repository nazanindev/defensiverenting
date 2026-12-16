-- The court money note says how the renter gets the money: usually by
-- suing, often in small claims court when the amount is under the state's
-- limit (decided 2026-12-15). "Usually" and "often" because some money is
-- won inside an eviction case, and the limit and the cases a small claims
-- court takes differ by state. The note is shared by every topic that
-- carries it, so published pages show the new words too. Words only.
UPDATE advice
SET body_md = 'Where this page says a court can award you money, you usually have to sue your landlord to get it. If the amount is under the limit your state sets, you can often sue in small claims court. You get the money only if you win your case and your landlord pays.'
WHERE slug = 'award-win-and-pays' AND language = 'en';
