-- A shorter landlord entry intro (decided 2026-12-23).
--
-- The intro stored in 000149 ran to about 150 words before the first
-- answer. This cut keeps its three points in order: it is not your fault,
-- the safe first steps, and the warnings describe the worst case.
UPDATE topics SET
    intro_before = 'A rented home is still your home. If your landlord keeps coming in without telling you first, it is not your fault.',
    intro_after  = E'Start with a record and a letter. Write down each time your landlord comes in, and ask in writing that they tell you first.\n\nSome steps on this page carry a risk. The warnings describe the worst case, so you can plan for it. They do not mean it will happen to you.\n\nIf your landlord locked you out, shut off your utilities (water, electric, gas) or took your things, see Locked Out.'
WHERE slug = 'landlord-entry';
