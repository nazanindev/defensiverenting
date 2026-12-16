-- The short warning beside a statement on ending a lease says how the risk
-- reaches the renter: the landlord can sue, and what to keep in case (decided 2026-12-15). The note
-- is shared by every topic that carries it, so published pages show the
-- new words too. Words only: no page gains or loses the note.
UPDATE advice
SET body_md = 'Even with a good reason to leave, your landlord can sue you for rent. A court might disagree with you. Keep your letters, photos and notices, so you can show a judge what happened.'
WHERE slug = 'leave-court-may-disagree' AND language = 'en';
