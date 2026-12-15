-- Landlord entry: the lease tip says what to look for (decided
-- 2026-12-15). In a state with no entry law the lease is the rulebook, and
-- a renter does not know that "quiet enjoyment" or "access" is the part
-- about the landlord coming in. The tip makes no claim about state law.
UPDATE advice SET body_md = 'Read your lease. Look for a part called "entry", "access" or "quiet enjoyment" (your right to live in your home in peace). It may say when your landlord can come in and how much notice they must give.'
WHERE slug = 'lease-entry-rules' AND language = 'en';
