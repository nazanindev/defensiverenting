-- Section verdicts are not carried back: the sections are read again.
DELETE FROM playbook_advice WHERE created_by = 'migration-000154';
UPDATE topics SET
    intro_after = E'Start with a record and a letter. Write down each time your landlord comes in, and ask in writing that they tell you first.\n\nSome steps on this page carry a risk. The warnings describe the worst case, so you can plan for it. They do not mean it will happen to you.\n\nIf your landlord locked you out, shut off your utilities (water, electric, gas) or took your things, see Locked Out.'
WHERE slug = 'landlord-entry';
