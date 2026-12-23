-- The landlord entry intro, now that the new pages are live.
--
-- 000129 took the intro back off the topic until the pages the loop built
-- were published. They were published on 2026-12-23. These are the words
-- approved on 2026-12-15, which replace the version in 000124.
UPDATE topics SET
    intro_before = 'A rented home is still your home. If your landlord keeps coming in without telling you first, it is not your fault, and there are things you can do. You can start without going to court.',
    intro_after  = E'Start with a record and a letter. Write down each time your landlord comes in. Then ask your landlord in writing to tell you before they come in. These are the safest first steps, and they help you show what happened if you need to later.\n\nSome steps carry a risk, such as saying no at the door or changing your locks. The warnings on this page describe the worst case, so you can plan for it. They do not mean it will happen to you. An eviction case or a lawsuit is your landlord''s choice, not an automatic step.\n\nIf you are in danger, get safe first. If your landlord locked you out, shut off your utilities (water, electric, gas) or took your things, see Locked Out.'
WHERE slug = 'landlord-entry';
