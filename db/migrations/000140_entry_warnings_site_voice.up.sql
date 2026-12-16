-- The two landlord entry warnings, on saying no and on changing the locks,
-- fall back to the site's own words where no source of the state backs
-- them (decided 2026-12-15). Both are general cautions: a landlord can
-- file an eviction case, and many leases do not allow new locks. A state's
-- own quote still shows as the source where one is on file.
UPDATE advice SET site_voice = true WHERE slug IN ('refuse-entry-risk', 'change-locks-risk');
