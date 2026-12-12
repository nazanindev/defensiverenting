-- Can't Pay Rent: the lines every page opens and closes its intro with,
-- approved 2026-12-12. They reassure first, name the eviction case in the
-- first paragraph, and say the landlord decides to file it.
UPDATE topics SET
    intro_before = 'Many renters fall behind on rent at some point, and you have options. If the rent stays unpaid, your landlord can decide to file an eviction case (a court case to make you move out). It is not an automatic step.',
    intro_after  = E'Try to work it out with your landlord first. Tell them in writing what you can pay and when, and keep a copy. A landlord who agrees to a payment plan may decide not to file an eviction case.\n\nIf you already have a notice to move out or court papers, read our guide on facing eviction next.'
WHERE slug = 'cant-pay-rent';
