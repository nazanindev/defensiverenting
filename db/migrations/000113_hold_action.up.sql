-- What a held page needs from a person (decided 2026-12-11).
--
-- A hold says why in a sentence. The dashboard also shows what kind of work
-- it is, from a short fixed list, so an editor can scan and filter by it:
-- read the law in a browser, add a source by hand, decide a question, or
-- confirm code quotes. Empty means the hold named none.
ALTER TABLE page_flags ADD COLUMN action TEXT NOT NULL DEFAULT ''
    CHECK (action IN ('', 'read-law', 'add-source', 'decide', 'confirm-quotes'));
