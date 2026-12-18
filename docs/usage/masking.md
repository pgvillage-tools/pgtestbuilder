# Masking

Masking replaces personal and other sensitive data while the rows are copied. The full design
(policy, detection, every method, locales, key columns, the audit report) is in
[Masking design](../design/masking-design.md).

## The Masking tab

**Masking tab** (masking stages M1–M5): detection, rules per column, and
masking during the Build.

- **Bulk actions** (1.4.2), on the columns the list shows (filter plus *Only sensitive-looking
  or with a rule*; tables without rows left out), each after a confirmation:
  *Set method...* (row "Shown columns:") gives them one method (the list shows per method how many
  shown columns it fits; columns it does not fit are skipped and named; the key methods are
  left out, they change whole key groups), e.g. *Not sensitive* for a lock column that is in
  every table; *Reset to suggestions...* puts them back to what the policy suggests;
  *No masking...* removes their rules, with a warning that names the
  sensitive-looking and key columns.
- A masking policy (`policies/default.json`, next to `profiles/`, written the first time) holds
  the name detectors (Dutch and English), content detectors, the method per category and the
  default locale. Edit it to tune detection for your environment; *Reload policy* reads it again.
- Detection by **name** right after connecting, and by **content** with *Detect*: a read-only
  sample (default 1,000 rows per table) checked for email, IBAN (mod-97), BSN (11-check), NL
  phone, postcode, IP address, credit card (Luhn) and NL license plate. Values are not kept.
  The results (category and reason per column, never values) are stored in the profile
  (`detected`, `detected_at`), so after a restart the tool still knows which columns are
  sensitive by their content. A new *Detect* replaces them. The Build confirmation and the
  Log warn when *Detect* has never been run for a source.
  Since 1.2.0 *Detect* skips ignored tables (not copied) and tables with 0 rows according to
  the statistics (earlier results for them are kept), reads text values up to their first
  4,000 characters, and a table that cannot be sampled (e.g. the 60-second statement timeout)
  is skipped with a warning instead of stopping *Detect*; its columns are then only checked by
  name. A table set from Ignore to another class after *Detect*: the Log says to run *Detect*
  again.
- **Changes after Detect** (1.1.0): when a *Detect* run changes what the policy suggests for a
  column (e.g. `customers.name` turns out to hold company names: `fake_full_name` →
  `fake_company`, or a column is newly sensitive-looking), a window lists the changes and offers
  *Update N rules* for the rules that still follow the old suggestion or have no rule yet. Rules
  you chose differently are listed but left alone.
- **Key columns** (primary keys, foreign keys incl. virtual ones, and the keys they refer to)
  only offer key-safe methods.
- Per column a method (only methods that fit the type); *Apply suggestions* sets the policy's
  method for every sensitive-looking column without a rule. Rules, policy name and locale are
  stored in the profile (`column_rules`).
- **Policy changes**: the profile records the policy its rules were saved with. When the policy
  has changed on loading (an extended `default.json`, a new version), a window lists what that
  changes for this schema and offers *Update N rules* in the same way.
- **Release check** (1.5.0): before every Build the same check as on the command line:
  sensitive-looking columns without a working rule, *Keep* without a reason, and a masking policy
  changed since the profile was saved. The tab's summary shows "release check: passed" or
  "⚠ release check: N problem(s)". With problems the Build confirmation lists them: *Fix first*
  (back to this tab), or *Build* with a typed reason, which goes into the Log and the audit report
  (*Release check*). Detect never run is a warning. Details: [Masking design §11](../design/masking-design.md#11-release-check-and-strict-privacy-mode-150).
- **Keep needs a reason** (1.5.0): in the method window and in *Set method...*; it is shown in the
  tab and the audit report. *Set method...* also has *Only columns without a rule*, to give the rest
  of a filter one decision (e.g. *Not sensitive*) without touching existing rules.
- **Strict privacy mode** (1.5.0, `"strict_privacy": true` in the policy): Detect must have run
  and be up to date, every column of a copied table needs a decision (keys too), partial masking
  needs a reason, and low-share detector hits mark a column "possibly sensitive".
- **Full replacement by default** (1.5.0): free text gets `lorem` (filler text) and JSON with
  personal data an empty *allowlist* (every value replaced, structure kept). `scrub` and JSON
  "all strings" or "paths" stay available but are **partially masked**: the tab and the audit
  report say so. In the method window of a JSON column: *Allowlist* (one path per line that may
  stay), *All strings*, or *Paths* (path = method). These are the defaults of a new policy; an
  existing `policies/default.json` keeps its own methods for `free_text` and `json_pii` until you
  change them there.
- **Applied in the Build** (M2): fake first / last / full name, email, phone, street, house
  number, postcode, city, address (NL dictionaries, or neutral `name_3f9a2c` values), valid NL
  IBAN (mod-97) and BSN (11-check), IP addresses in documentation ranges, partial
  (`**** **** **** 1234`), keyed hash, NULL, fixed value, noise (± %), date shift (± days),
  date truncate and **Type4Type** (1.1.0: every character replaced by a random one of the same
  type, `AA11BB` → `EV68CS`; a catch-all for columns without a better method; with
  `"fallback_method": "type4type"` in the policy, *Apply suggestions* gives it to sensitive-looking
  columns whose category method does not fit, see [Masking design](../design/masking-design.md)). Locales **NL, DE, UK** and neutral: per policy, database, column, or per
  row from a country column (`locale_from`); names, addresses, phone numbers, IBANs and national
  IDs (BSN, Steuer-ID, National Insurance number) of that country. **Locale files** (1.1.0) in
  `locales/` next to `policies/`: change the word lists of NL, DE and UK, or add a locale (e.g.
  FR) with its lists and format patterns: *New locale...* in the Masking tab writes a file with
  placeholders, default formats and help texts, and opens it ([Masking design §5](../design/masking-design.md#5-locale-in-layers)). BE was removed in 1.1.0. German,
  French and English column names are recognised too (see [Masking design §5](../design/masking-design.md#5-locale-in-layers)).
- A **random Build key** per Build: the same value gets the same masked value in every table of
  that Build, a different one in the next Build. The key is loaded with COPY into a temporary
  table in the source session (never in an SQL text, the server log or the profile).
- **Key columns** (M3): `key_map` maps every value one-to-one to another value of the same shape
  (a BSN stays a valid BSN, an IBAN a valid IBAN, `E01000` → `K40284`); `key_hash` gives a long
  keyed hash (optionally as an email address). Columns linked by foreign keys (real or virtual,
  over several levels) form a key group: a rule on one column masks the whole group the same
  way, so all references stay valid. The others show *masked via <column>*.
- **Free text, JSON, arrays, shuffle** (M4): `scrub` replaces emails, IBANs, card numbers,
  IP addresses, BSNs, phone numbers, street + house number and postcode + city inside a text
  (names without a pattern are not found; `lorem` replaces the whole text); `json` masks the
  strings in JSON by key name (email, phone, …) and scrubs the rest, or only the paths you
  give; arrays are masked per element; `shuffle` permutes the real values between the rows.
- **JSON paths**: the method dialog of a JSON column has a paths box and *Fill from Detect*
  (the paths where Detect found personal data); paths are about 3–4× faster than "all strings",
  but only the listed paths are masked. "All strings" is about 6× faster since 1.1.0 (the
  method per JSON key is looked up once per Build).
- **Preview** (M5): original next to masked for 5 rows of every masked column in the list (use
  the filter for one table), with a key of its own; read-only, nothing stored.
- **Audit report** after every Build in `audit/` (next to `profiles/`), as text, Markdown, PDF
  and JSON: source, target, seed, policy and its fingerprint, last Detect, masking per method, every
  masked column with method, locale, options as applied and rows, the key groups, columns with a
  rule in empty tables, every sensitive-looking column that was **not** masked (with the reason),
  the Build context (table classes and rows copied, virtual FKs), and a time breakdown (parts of
  the Build, copy per table, slowest selection and key/index steps).
  Own layout for the `.md` (logo, headings, order, approval table): copy
  `audit/template_example.md` to `audit/template.md` and edit it (see [Masking design §8](../design/masking-design.md#8-audit-report)).
