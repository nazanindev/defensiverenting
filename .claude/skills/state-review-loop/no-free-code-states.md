# States with no fetchable official code (decided 2026-10-02)

Georgia, Tennessee, Mississippi and Arkansas publish their official code only through Lexis. Indiana's code site (iga.in.gov) blocks software. Never fetch any LexisNexis address, and never cite Justia, FindLaw or any other code mirror.

## Citing the code itself (ADR-038, 2026-12-05)

For Arkansas, Georgia, Mississippi and Tennessee only, a statement may cite the official code when none of the sources below has the words.

- The citation's URL is the state's public-access page: `https://www.lexisnexis.com/hottopics/arcode/`, `.../gacode/`, `.../mscode/` or `.../tncode/`. Nothing else on LexisNexis is a source.
- Kind `statute`. The locator names the section, for example `T.C.A. § 66-28-507(c)`. The quote is the section's words.
- No command fetches that page, and you do not either. Read the section on a code mirror (Justia is allowed as a research lead) and copy the words exactly. Never cite the mirror.
- The quote is stored unconfirmed. A person reads the section on the state's page and confirms it on the page screen. The page cannot be published before that.
- Prefer a source below when it has the same words. Software can check those every week.
- Indiana is not in this rule. Its code is not on Lexis.
- **Once a statement cites the code, it states the rule plainly.** Take "Legal Aid's booklet says ..." out of its words and let the citation carry the source (check `source-in-text`). A statement backed only by a booklet keeps that wording: there it is the honest one.
- A step is written as the step. "It says to check with a lawyer" becomes "Check with a lawyer."

## What you may cite instead

1. **A government copy.** A government office's own publication that reprints the law or states the rule with its section number: the attorney general, the courts, a state or county agency. Kind `gov_guidance`. It must be on a government domain (.gov, a state domain, a court site) or one listed below. A county page that only uploaded someone else's printout does not count unless it is listed below.
   - Publisher names the office and how current the copy says it is, for example "Mississippi Attorney General (Miss. Code 89-8, as amended through 2018)". If the copy gives no date, write "undated".
2. **A passed law.** The act as passed, on the legislature's own site. Kind `statute`. Quote only words that are law now: never quote struck-out text, and in a PDF where you cannot tell struck from added words, quote only a section that is entirely new.
3. **A court opinion.** Kind `court_ruling`. Use the court's own site. Tennessee court PDFs block software, so for Tennessee only, a courtlistener.com copy of a Tennessee opinion is allowed. Quote the statute words the opinion quotes, and say the court quoted them.

**Newer law check.** Before you quote a government copy, check the newer-law list for your state below. If a later law changed that section, quote the passed law instead, or drop the fact.

## Skip these pages (no government source; her call 2026-10-02)

- Tennessee: entry, rent increases.
- Arkansas: entry, can't pay rent.
- Indiana: entry, rent increases.
Georgia and Mississippi: draft all 7 unless a topic turns out to have no government source; then stop and report, do not write a thin page.

## Per-state sources (all fetch clean through fetch_source as of 2026-10-02)

**Georgia**
- Dept. of Community Affairs, Georgia Landlord-Tenant Handbook, revised 8-29-24: https://dca.georgia.gov/document/manuals/georgia-landlord-tenant-handbook-english/download
- Safe at Home Act (HB 404, 2024) as passed: https://gov.georgia.gov/document/2024-signed-legislation/hb-404/download (repairs and fit to live in 44-7-13, cooling as a utility 44-7-14.1, deposit cap 44-7-30.1, 3-business-day pay-or-leave notice 44-7-50; leases entered or renewed on or after 7-1-2024).
- The HB 404 PDF prints a line number at the start of every line, and the numbers sit inside the text. A quote cannot run across a line break: quote the words of one line, or cite the same url twice with one piece each.
- The handbook PDF is two columns; some passages interleave. Quote only passages that read cleanly as one run of text.
- Newer law: a 2026 act changes 44-7-50 from 2027-01-01 (sealing of eviction records). Not in effect yet; do not write it as current law.

**Mississippi**
- Attorney General consumer guide, reprints Miss. Code 89-8 "As Amended through the 2018 Legislative Session": https://attorneygenerallynnfitch.com/wp-content/uploads/2021/07/Residential-Landlord-and-Tenant-Act.pdf (the AG office's own site).
- Newer law (legislature bill pages; struck text is dropped by the fetcher). The AG copy is OUT OF DATE for every section below: quote these sections from the bill, never from the AG copy.
  - 2022 SB 2461 (as sent to governor): https://billstatus.ls.state.ms.us/documents/2022/html/SB/2400-2499/SB2461SG.htm . Amends 89-8-3, 89-8-7 (definitions), 89-8-9, 89-8-11, 89-8-13 (ending the tenancy, notices), 89-8-15 (repairs), 89-8-17, 89-8-19, and eviction sections 89-7-27 to 89-7-47. Creates the eviction process 89-8-31 to 89-8-45.
  - 2025 SB 2328 (as sent to governor): https://billstatus.ls.state.ms.us/documents/2025/html/SB/2300-2399/SB2328SG.htm . Amends 89-8-3, 89-8-31, 89-8-35, 89-8-39 again: for these four, quote the 2025 bill.
  - 2023 HB 65 (domestic violence lease exit) DIED. It is not law. Never cite it.
  - The AG copy is still fine for sections no bill above touched, such as 89-8-5, 89-8-21 (deposits), 89-8-23, 89-8-25, 89-8-27.
  - In the bill pages, "* * *" marks where struck words were removed. A quote may not span "* * *": quote the words on one side of it.

**Tennessee** (URLTA, T.C.A. 66-28, applies only in 17 counties: Anderson, Blount, Bradley, Davidson, Hamilton, Knox, Madison, Maury, Montgomery, Rutherford, Sevier, Shelby, Sullivan, Sumner, Washington, Williamson, Wilson. Every statement says which counties it covers. The Legal Aid booklets list the 17 counties but never name the act: a statement may say "covered by the landlord-tenant act" only if one of its own quotes names the act (a court opinion quoting 66-28-102 can). Otherwise say "In 17 Tennessee counties (Anderson, ... Wilson)" or "In the 17 counties listed in the Legal Aid Society renter booklet", citing the booklet's county-list line. The TN AG laws page lists 19 counties and is wrong: never cite it for coverage.)
- Renter brochures hosted by the TN Dept. of Health (written by Legal Aid Society; plain language, no section numbers; two-column layout, keep quotes to one line):
  - URLTA counties: https://www.tn.gov/content/dam/tn/health/documents/healthy-places/healthy-homes/HHW_LAS_TN_URLTA_Renters_Rights.pdf
  - Other counties: https://www.tn.gov/content/dam/tn/health/documents/healthy-places/healthy-homes/HHW_LAS_TN_Rural_Renters_Rights.pdf (do not repeat its mid-lease rent increase line)
- Smith v. Meek, TN Court of Appeals, 7-28-2025 (quotes 66-28-304(a)(2), 66-28-501(a), 66-28-401, 66-28-516): https://www.courtlistener.com/opinion/10642837/stacie-smith-v-gary-meek/ (verified; the bare id url returns a 404 page)
- Eviction: https://sheriff.nashville.gov/civil-warrants-division/ , https://gs4.shelbycountytn.gov/FAQ.aspx?QID=70
- Local help: https://www.tncourts.gov/Eviction%20Resources , nashville.gov fair housing page, TN AG complaint page.
- Newer law: Public Chapter 907 of 2024 (from 1-1-2025): landlord must give the manager, an agent for notices, and a phone, email or portal for repairs (66-28-302). The brochures predate it. There is NO Tennessee deposit cap (the 2024 junk fee bill failed).

**Arkansas**
- Attorney General renter page (undated, no section numbers): https://arkansasag.gov/divisions/public-protection/homes/landlord-and-tenant-rights/ . Never cite its "as is" / no duty to maintain line: wrong for leases from 11-1-2021.
- Act 1052 of 2021, section 1 only (18-17-502, all new text): https://arkleg.state.ar.us/Home/FTPDocument?path=%2FACTS%2F2021R%2FPublic%2FACT1052.pdf . Section 2 (18-60-307) mixes struck and new words: do not quote it.
- Little Rock renter ordinance (Code 8-588 to 8-591), adopted version "O-Renters Rights.pdf" on littlerock.gov. Its "18-17-901" criminal eviction cite is wrong (criminal statute is 18-16-101).
- Act 159 of 2017 (failure to vacate, 18-16-101, still in force as far as we know): arkleg ACT159.pdf. Write it carefully.
- Act 459 of 2025 (14-16-601, no local rent or deposit rules): mixed markup, only clean lines.
- Local help: https://www.arcourts.gov/directories/resources

**Indiana**
- Indiana Supreme Court, Office of Court Services, Small Claims Manual, updated 12/23/2025: https://www.in.gov/courts/files/small-claims-manual.pdf (keep each quote inside one page; footer text sits between pages).
- Vermillion County Health Dept copy of IC 32-31-7 and 32-31-8 (official code text, current to at least P.L.266-2017): https://www.in.gov/localhealth/vermillioncounty/files/Indiana-Code-for-Tenant-and-Landlord-Rights.pdf
- Court of Appeals opinions on the courts' own site (public.courts.in.gov/Decisions/api/Document/Opinion?Id=...): Wang v. Sun 22A-SC-1473 (2023, quotes 32-31-3-12(a)-(b), 32-31-8-6(b)(2)); Walking w/Jesus Ministries v. Alexander 24A-EV-419 (2024, quotes 32-31-1-6 10-day notice); Maple Tree v. Rebollo (2025, 32-31-8-5(2)).
- Courts housing page https://www.in.gov/courts/housing/ ; local help https://faqs.in.gov (State Information Center), Indiana Legal Services.
- Newer law: SEA 142 (2025) eviction record sealing, IC 32-31-11. Indiana Legal Help is a nonprofit, not a court: local help only.
