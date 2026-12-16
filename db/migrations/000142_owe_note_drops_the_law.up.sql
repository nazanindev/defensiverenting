-- The note on what a renter owes no longer opens with "This is the rule the
-- law sets" (decided 2026-12-15). It sits under statements that cite only a
-- guide, a legal aid page or a court ruling on some pages, where that is
-- not true. The source line already names the law where there is one. It
-- also says who disagrees with whom. The note is shared, so published pages
-- show the new words too. Words only.
UPDATE advice
SET body_md = 'If you and your landlord disagree about how much you owe, your landlord can sue you. Then a court decides the amount.'
WHERE slug = 'owe-court-decides' AND language = 'en';
