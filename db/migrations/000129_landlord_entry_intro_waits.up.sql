-- The landlord entry intro waits for the new pages (decided 2026-12-12).
--
-- 000124 stored the topic's intro. The public page reads it straight from
-- the topic, so it showed on the live pages at deploy. Those pages are the
-- old ones: they carry no warnings and still hold lockout statements, so
-- "the warnings on this page" and "See Locked Out" do not fit them. The
-- words were approved for the pages the loop is building. They go back, as
-- written in 000124, when those pages publish.
UPDATE topics SET intro_before = '', intro_after = '' WHERE slug = 'landlord-entry';
