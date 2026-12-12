-- Landlord entry, after the first pilot page (decided 2026-12-11).
--
-- 1. The locks warning says what a source says. No government or legal aid
--    page was found, national or in the three pilot states, that says a
--    renter who changes the locks can be evicted. What sources do say, in
--    every state, is that breaking the lease is a reason for eviction. The
--    warning now ties the risk to the lease.
--
-- 2. Both warnings stay backed state by state, not the site's own voice.
--    The loop refuses to attach an unbacked warning, so the quotes for the
--    three pilot states are filed here. Each was read from the live page
--    with the checker's own fetch and matched word for word. In Wyoming
--    the court's handout says a renter who breaks the renter's duties or
--    prohibited acts can be evicted; refusing entry is one of those acts,
--    and the page's own statement cites that section.
--
-- 3. The statement on what record to keep (write to the landlord, keep a
--    log) is a named extra that is never cut. The first pilot run cut it
--    to meet the word cap. It was the first thing on the page a renter
--    could do.
--
-- 4. The intro every page of the topic shares.

UPDATE advice SET
    lead = 'Read your lease before you change the locks.',
    body_md = 'Many leases do not allow new locks without the landlord''s permission. Breaking a rule in your lease can lead to an eviction case. If you are in danger, get safe first. Then talk to [a local tenant rights group or a lawyer](/local-help).'
WHERE slug = 'change-locks-risk';

INSERT INTO sources (url, publisher, kind, jurisdiction_id)
SELECT 'https://oag.ca.gov/consumers/general/landlord-tenant-issues', 'California Attorney General', 'gov_guidance', j.id FROM jurisdictions j WHERE j.slug = 'california'
ON CONFLICT (url) DO UPDATE SET jurisdiction_id = COALESCE(sources.jurisdiction_id, EXCLUDED.jurisdiction_id);
INSERT INTO advice_citations (advice_id, source_id, quote, position)
SELECT a.id, s.id, '“At fault” evictions include: Nonpayment of rent Breach of a material term of the lease Nuisance, waste, or using the unit for unlawful purposes Criminal activity committed on the premises or criminal activity that is directed at the owner or its agent Refusal to allow lawful entry', 10
FROM advice a, sources s JOIN jurisdictions j ON j.id = s.jurisdiction_id
WHERE a.slug = 'refuse-entry-risk' AND s.url = 'https://oag.ca.gov/consumers/general/landlord-tenant-issues' AND j.slug = 'california'
  AND s.kind IN ('gov_guidance', 'nonprofit')
  AND NOT EXISTS (SELECT 1 FROM advice_citations c WHERE c.advice_id = a.id AND c.source_id = s.id AND c.quote = '“At fault” evictions include: Nonpayment of rent Breach of a material term of the lease Nuisance, waste, or using the unit for unlawful purposes Criminal activity committed on the premises or criminal activity that is directed at the owner or its agent Refusal to allow lawful entry');

INSERT INTO advice_citations (advice_id, source_id, quote, position)
SELECT a.id, s.id, '“At fault” evictions include: Nonpayment of rent Breach of a material term of the lease', 10
FROM advice a, sources s JOIN jurisdictions j ON j.id = s.jurisdiction_id
WHERE a.slug = 'change-locks-risk' AND s.url = 'https://oag.ca.gov/consumers/general/landlord-tenant-issues' AND j.slug = 'california'
  AND s.kind IN ('gov_guidance', 'nonprofit')
  AND NOT EXISTS (SELECT 1 FROM advice_citations c WHERE c.advice_id = a.id AND c.source_id = s.id AND c.quote = '“At fault” evictions include: Nonpayment of rent Breach of a material term of the lease');

INSERT INTO sources (url, publisher, kind, jurisdiction_id)
SELECT 'https://www.lascinti.org/wp-content/uploads/Landlord-unlawful-entry.pdf', 'Legal Aid Society of Greater Cincinnati', 'nonprofit', j.id FROM jurisdictions j WHERE j.slug = 'ohio'
ON CONFLICT (url) DO UPDATE SET jurisdiction_id = COALESCE(sources.jurisdiction_id, EXCLUDED.jurisdiction_id);
INSERT INTO advice_citations (advice_id, source_id, quote, position)
SELECT a.id, s.id, 'Refusing a proper request to enter can be grounds for terminating the lease or eviction', 10
FROM advice a, sources s JOIN jurisdictions j ON j.id = s.jurisdiction_id
WHERE a.slug = 'refuse-entry-risk' AND s.url = 'https://www.lascinti.org/wp-content/uploads/Landlord-unlawful-entry.pdf' AND j.slug = 'ohio'
  AND s.kind IN ('gov_guidance', 'nonprofit')
  AND NOT EXISTS (SELECT 1 FROM advice_citations c WHERE c.advice_id = a.id AND c.source_id = s.id AND c.quote = 'Refusing a proper request to enter can be grounds for terminating the lease or eviction');

INSERT INTO sources (url, publisher, kind, jurisdiction_id)
SELECT 'https://lasclev.org/?p=21397', 'Legal Aid Society of Cleveland', 'nonprofit', j.id FROM jurisdictions j WHERE j.slug = 'ohio'
ON CONFLICT (url) DO UPDATE SET jurisdiction_id = COALESCE(sources.jurisdiction_id, EXCLUDED.jurisdiction_id);
INSERT INTO advice_citations (advice_id, source_id, quote, position)
SELECT a.id, s.id, 'A landlord may bring an eviction action against a tenant when the tenant has Failed to pay rent on time Occupied the unit after the termination or expiration of the rental agreement Breached the lease agreement', 10
FROM advice a, sources s JOIN jurisdictions j ON j.id = s.jurisdiction_id
WHERE a.slug = 'change-locks-risk' AND s.url = 'https://lasclev.org/?p=21397' AND j.slug = 'ohio'
  AND s.kind IN ('gov_guidance', 'nonprofit')
  AND NOT EXISTS (SELECT 1 FROM advice_citations c WHERE c.advice_id = a.id AND c.source_id = s.id AND c.quote = 'A landlord may bring an eviction action against a tenant when the tenant has Failed to pay rent on time Occupied the unit after the termination or expiration of the rental agreement Breached the lease agreement');

INSERT INTO sources (url, publisher, kind, jurisdiction_id)
SELECT 'https://www.wyocourts.gov/app/uploads/2025/04/Eviction-Handout.pdf', 'Wyoming Judicial Branch', 'gov_guidance', j.id FROM jurisdictions j WHERE j.slug = 'wyoming'
ON CONFLICT (url) DO UPDATE SET jurisdiction_id = COALESCE(sources.jurisdiction_id, EXCLUDED.jurisdiction_id);
INSERT INTO advice_citations (advice_id, source_id, quote, position)
SELECT a.id, s.id, 'The renter violates the renter’s duties or prohibited acts sections of the Wyoming Residential Rental Property Act (W.S. §§ 1-21-1204-1205).', 10
FROM advice a, sources s JOIN jurisdictions j ON j.id = s.jurisdiction_id
WHERE a.slug = 'refuse-entry-risk' AND s.url = 'https://www.wyocourts.gov/app/uploads/2025/04/Eviction-Handout.pdf' AND j.slug = 'wyoming'
  AND s.kind IN ('gov_guidance', 'nonprofit')
  AND NOT EXISTS (SELECT 1 FROM advice_citations c WHERE c.advice_id = a.id AND c.source_id = s.id AND c.quote = 'The renter violates the renter’s duties or prohibited acts sections of the Wyoming Residential Rental Property Act (W.S. §§ 1-21-1204-1205).');

INSERT INTO advice_citations (advice_id, source_id, quote, position)
SELECT a.id, s.id, 'The renter violates terms of the lease', 10
FROM advice a, sources s JOIN jurisdictions j ON j.id = s.jurisdiction_id
WHERE a.slug = 'change-locks-risk' AND s.url = 'https://www.wyocourts.gov/app/uploads/2025/04/Eviction-Handout.pdf' AND j.slug = 'wyoming'
  AND s.kind IN ('gov_guidance', 'nonprofit')
  AND NOT EXISTS (SELECT 1 FROM advice_citations c WHERE c.advice_id = a.id AND c.source_id = s.id AND c.quote = 'The renter violates terms of the lease');

INSERT INTO topic_questions (topic_id, concept_id, role, stage, position, answer, never_cut)
SELECT t.id, c.id, 'extra', '', 100, '', true
FROM topics t, concepts c
WHERE t.slug = 'landlord-entry' AND c.slug = 'records-and-evidence';

UPDATE topics SET
    intro_before = 'A rented home is still your home. This page says when your landlord can come in, and what you can do when they come in without notice.',
    intro_after  = E'If the entries do not stop, start with a record and a letter. Write down each entry, and ask your landlord in writing to follow the rules. That is the safest first step.\n\nSaying no at the door and changing your locks each carry a risk. The warnings on this page describe the worst case, so you can plan for it. If you are in danger, get safe first.\n\nIf your landlord locked you out, shut off your utilities or took your things, that is a different problem. See Locked Out.',
    order_rules = array_replace(order_rules,
        'A page may also hold one statement on retaliation, one on harassment or quiet enjoyment, and one local rule.',
        'A statement on what record to keep (write to the landlord, keep a log) is never cut and does not count as an extra. A page may also hold one statement on retaliation, one on harassment or quiet enjoyment, and one local rule.')
WHERE slug = 'landlord-entry';
