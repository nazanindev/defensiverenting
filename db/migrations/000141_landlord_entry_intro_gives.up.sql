-- The intro lines of a landlord entry page are held to what the page covers
-- (decided 2026-12-15): two of the three pilot pages still promised
-- lockouts, utility shutoffs and court orders that had left the page. The
-- lines also give the days of notice where the notice statement gives days.
UPDATE topics SET intro_gives = 'entry-notice-period' WHERE slug = 'landlord-entry';
