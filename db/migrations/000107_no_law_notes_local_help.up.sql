-- The notes that say no law was found send the renter to a local tenant
-- rights group or a lawyer. Those words now link to the place's own Local
-- Help page (decided 2026-12-09). A note is one text for every place, so
-- its link carries the address /local-help and the page renderer points it
-- at the place's page. Where the place has no Local Help page published,
-- the words show with no link.

UPDATE advice SET body_md = replace(body_md,
    'Ask a local tenant rights group or a lawyer about your situation.',
    'Ask [a local tenant rights group or a lawyer](/local-help) about your situation.')
WHERE slug IN ('no-law-unsafe-home', 'no-law-new-renter', 'no-law-guide-says');
