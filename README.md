# pgTestBuilder

Desktop tool (Go + Fyne) that copies a **referentially sane subset** of a PostgreSQL schema
into a new schema, for building test databases. See `DESIGN.md` for the full design.

## Status: version 1.4.3 (2026-12-11)

All 6 stages of the design are built, plus masking, the audit report, the command line, packages
and locale files. New per version:

- **1.4.3**: unique-safe masking on UNIQUE columns (equal fake names, companies and logins
  numbered, Type4Type one-to-one), the option *Add a counter (every value unique)* per column
  (also in *Set method...*), and the method *Fake username* with login detection (MASKING.md §4).
- **1.4.2**: the table class *Structure only* (created empty, foreign keys to it NOT VALID), the
  reachability check on the Tables tab ("⚠ not reached from a driving table"), *Set method...*,
  *Reset to suggestions...* and *No masking...* for the shown columns on the Masking tab (with a
  tidier layout), the *Structure SQL* window usable on very large schemas, no virtual FK
  suggestion of a column to itself, and the Ginkgo tests (138 specs, see Tests).
- **1.4.1**: the table class *Parent only*, where the rows of a table come from in the Preview
  (with the hint "consider Parent only"), and temporary source indexes only proposed when they
  help (below 2%).
- **1.4.0**: temporary source indexes (proposed before Calculate and Build, created only with
  your approval, dropped afterwards) and an About window (Help → About pgTestBuilder).
- **1.3.0**: the detailed log (every SQL statement and step with its duration, "Where the time
  went") and the log analyser, and a faster selection and Build (Calculate 9.1 s -> 5.5 s, Build
  23.3 s -> 14.2 s on a 42-table test schema): EXPLAIN only for large tables, one call per Build
  step, fewer ANALYZEs.
- **1.2.1**: the server product in the checks and the audit report with a warning for PostgreSQL
  forks (e.g. EDB), skipped tables counted in the *Detect* summary, and three startup lines in
  the Log.
- **1.2.0**: one shared data folder per computer for every user, PostgreSQL 15 and newer,
  setting the class of many tables at once with a name pattern, a faster and more robust
  *Detect* on large schemas, schemas without tables hidden in the schema list, relationship
  suggestions for ignored tables left out, and the right version in the Linux and Windows
  packages.

Open work: `TODO.md` on the stick.

Working now:

- **Source login** popup at startup (with schema), checks: PostgreSQL 15+, schema exists,
  USAGE and SELECT rights, TEMP right (needed later for selecting rows).
- **Target login** ("Target..." button). The default schema name follows the database typed in
  the form: in the **source database** it must differ from the source (`ni_{source schema}`, also
  for every schema of a set); in **another database** the source names are
  kept. It changes along when you change host, port or database, until you type a name yourself.
  On connecting, the servers are compared (not the typed names, so `localhost` and `10.0.0.3` for
  the same server are caught too): when the target is the source database and a name equals a
  source schema, pgTestBuilder offers names with `ni_` instead of only refusing. Checks:
  PostgreSQL 15+ and at least the source's major version, not the source schema itself, name ≤ 63 characters, schema exists / may be
  created / may be dropped, role of the source login exists and may become owner.
- **Several schemas as one source** (an application split over schemas, e.g. `nibent_core`,
  `nibent_hr`, `nibent_fleet`): in the source login, type the schemas separated by commas or
  click **Choose...** to tick them in a list. The list shows the table count of every schema and
  the schemas it has foreign keys with; *Add linked schemas* ticks those too. Schemas without tables
  are hidden unless *Show schemas without tables* is ticked (EDB Postgres Advanced Server also
  keeps its Oracle-style packages and types, e.g. `dbms_aq`, as schemas). Then:
  - tables are shown as `schema.table` everywhere (tabs, Log, audit report);
  - foreign keys between the selected schemas are followed in the selection and recreated in the
    copy, pointing to the new target schemas; FKs to schemas that are not selected are listed and
    left out, as before;
  - virtual FKs may cross schemas (`nibent_hr.hr_notes.employee_id` → `nibent_core.employees.id`
    is suggested automatically: a table in the child's own schema wins, otherwise the name must be
    unique);
  - masking key groups follow the FKs across the schemas: the BSN in `core.persons`,
    `hr.payslips` and `fleet.private_use_declarations` gets the same masked value everywhere;
  - **target**: one target schema per source schema, separated by commas, in the same order
    (default: `ni_` before each name in the source database, the same names in another
    database). Every target schema is checked; in the source database none may be one of the
    source schemas. Build creates them all in one transaction (to confirm, type the first name);
  - one profile and one audit report for the whole set, e.g. profile
    `10.0.0.3_5432_nidemo_nibent_core+fleet+hr.json`, report `ni_nibent_core+fleet+hr_<time>.md`.
  With one schema everything works as before (same profile file, same SQL).
- **Reading the schema**: tables, columns, primary keys, foreign keys (composite, to UNIQUE
  columns, self references, NOT ENFORCED, temporal). Tables that were never analyzed are counted
  (max 5 seconds per table).
- **Tables tab**: suggested class per table (Full / Driving / Follow / Ignore) with the reason,
  or *Parent only* (1.4.1) or *Structure only* (1.4.2), both never suggested (the DBA chooses them),
  ★ driving candidates, filter, sort, percentage per driving table. The name filter takes a
  pattern too (1.2.0): `his_%` or `his_*` = every table starting with `his_` (`%` and `*` = any
  text, `_` is an ordinary character). **Set class for shown tables...** gives every table in
  the list the same class (and % for Driving) after a confirmation, e.g. Ignore for all `his_%`
  tables in one go.
- **Relationships tab** (stage 2):
  - all real foreign keys with a *Follow* checkbox (untick = still created in the target, but
    not used to select rows), with notes: composite, self reference, to a unique key,
    NOT ENFORCED, deferrable, temporal, outside the schema;
  - **virtual foreign keys**: add / edit / delete, multi-column, optional condition for
    polymorphic tables (e.g. `entity_type = 'customer'`), orphan option (leave out / copy anyway /
    set NULL); checked on save (columns, types, unique parent key, duplicates);
  - **orphan count** per virtual FK on the source (in a read-only transaction);
  - **suggestions** from column names (`customer_id` → `customers.id`,
    `currency_code` → `currencies.code`) to accept or reject (rejections are remembered).
    Suggestions with a table of class Ignore are not shown (that table is not copied); they come
    back when the table gets another class.
  - Virtual FKs and "do not follow" immediately change the suggested classification.
- **Calculate + Preview tab** (stage 3): selects the rows on the source in one read-only
  snapshot and shows per table: source rows, selected rows, %, chosen (driving/full), added as
  children, added as parents, plus notices (tables with no rows, rows pointing to ignored
  tables, left-out orphans, driving tables above their percentage). Calculate becomes Cancel
  while running. The preview is marked outdated after every change.
  - Driving rows are chosen by a hash of the key and the seed: same seed + same data = same rows.
    Empty seed = random; the seed used is shown, type it in Seed to repeat a selection.
  - Down (children) never adds rows to Full or driving tables. Up (parents) always adds what is
    needed. Parents are never followed down.
  - A foreign key that is not followed selects no children, but its parents are still copied
    (it is created in the target). NOT ENFORCED + not followed is skipped completely.
- **Build with data** (stage 5): runs the selection on the source (read-only snapshot), rebuilds
  the target schema and copies the selected rows, all in **one target transaction**:
  tables → data → keys, indexes, foreign keys (checked against the copied rows), views, triggers,
  row level security → comments, grants, sequence values, refresh of materialized views →
  ANALYZE → owners.
  - Rows stream table by table from the source (`COPY ... TO STDOUT`) into the target
    (`COPY ... FROM STDIN`), text format, never a whole table in memory.
  - The number of copied rows is checked per table against the selection.
  - Generated columns are not copied (the target computes them); orphans of virtual FKs with
    *Set NULL* get NULL; ordinary tables are read with `ONLY` (no rows of inheritance children).
  - Empty Seed: the Build uses the seed of the current Preview, so it copies what Preview showed.
  - Data masking (`mask.go`): each masked column is an SQL expression in the COPY on the
    source, so unmasked values never leave the source server (see the Masking tab below).
- **Structure SQL + Build** (stage 4): reads all objects of the source schema and rebuilds them
  in the target schema:
  types (enum, domain, composite, range), functions and procedures, sequences (with their current
  values), tables (identity, generated and serial columns, defaults, collations, partitions,
  unlogged, inheritance, storage options), keys, check / exclusion constraints, indexes, foreign
  keys, views and materialized views (in dependency order), triggers (incl. disabled state),
  rules, row level security and policies, statistics objects, comments, grants; owner = the
  source login user.
  - *Structure SQL* shows the whole script (copy / save as).
  - *Build* asks to type the schema name, then drops and rebuilds the target schema in one
    transaction (an error or Cancel leaves the target unchanged). Without a checked target,
    Build first opens the Target popup.
  - Every statement runs in a savepoint; statements that need something not created yet are
    retried after the others. Objects that depend on ignored tables are skipped with a warning.
  - The source schema name is replaced in function bodies, in `SET search_path` and in
    `'schema'::regnamespace` references (each reported as a warning).
  - Not copied (reported): aggregates, operators, operator classes/families, collations,
    conversions, text search objects, foreign tables, base types, range CANONICAL functions.
  - Grants or policies for roles that do not exist on the target are skipped with a warning.
- **Masking tab** (masking stages M1–M5, see `MASKING.md`): detection, rules per column, and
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
  - Warning only: sensitive-looking columns without a usable rule are counted in the tab, in the
    Build confirmation and listed in the Log; the Build is not blocked.
  - **Applied in the Build** (M2): fake first / last / full name, email, phone, street, house
    number, postcode, city, address (NL dictionaries, or neutral `name_3f9a2c` values), valid NL
    IBAN (mod-97) and BSN (11-check), IP addresses in documentation ranges, partial
    (`**** **** **** 1234`), keyed hash, NULL, fixed value, noise (± %), date shift (± days),
    date truncate and **Type4Type** (1.1.0: every character replaced by a random one of the same
    type, `AA11BB` → `EV68CS`; a catch-all for columns without a better method; with
    `"fallback_method": "type4type"` in the policy, *Apply suggestions* gives it to sensitive-looking
    columns whose category method does not fit, see MASKING.md). Locales **NL, DE, UK** and neutral: per policy, database, column, or per
    row from a country column (`locale_from`); names, addresses, phone numbers, IBANs and national
    IDs (BSN, Steuer-ID, National Insurance number) of that country. **Locale files** (1.1.0) in
    `locales/` next to `policies/`: change the word lists of NL, DE and UK, or add a locale (e.g.
    FR) with its lists and format patterns: *New locale...* in the Masking tab writes a file with
    placeholders, default formats and help texts, and opens it (MASKING.md §5). BE was removed in 1.1.0. German,
    French and English column names are recognised too (see MASKING.md §5).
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
    `audit/template_example.md` to `audit/template.md` and edit it (see MASKING.md §8).
- **Query plans of slow selection steps**: before every selection step the tool asks PostgreSQL
  for its plan (`EXPLAIN` without `ANALYZE`: nothing is executed or changed on the source). When
  the step takes 5 seconds or more, the plan is written to the Log under the `Slow:` line and
  into the audit report (collapsible in the `.md`).
- **Log tab**: filter (e.g. `Slow`), *Copy* (the shown lines to the clipboard) and
  *Export log...* (the shown lines to a text file).
- **Detailed log** (1.3.0): tick *Detailed log to file* next to *Calculate* (off at every start) to
  write everything the tool does to `logs/pgTestBuilder_<date>_<time>_<OS user>.log` in the data
  folder: every SQL statement on source and target with its duration and rows (errors with
  SQLSTATE, detail, hint and position), every Build step (table, key, index, foreign key, view,
  ANALYZE, owner), every copy (rows, rows/s, bytes, progress every 10 seconds), every selection
  step, Detect per table, the Log lines and actions such as class changes. At the end of every
  Calculate, Build and Detect: "Where the time went" (phases with their share, the 20 slowest
  steps, the time per kind of step). *Open detailed log* in the Log tab opens the file (or the `logs` folder).
  Never in it: data values, sampled values, passwords, the Build key, query parameter values.
  Lines are tab-separated (time, run, kind, object, duration, rows, text). The file is deleted
  when pgTestBuilder closes, unless you choose *Keep the log file* in the question at closing;
  after a crash it stays.
- **Temporary source indexes** (1.4.0): before *Calculate* and *Build* pgTestBuilder checks
  whether indexes on the source would speed up its own selection: the steps that look up child
  rows by their foreign key, on child tables above 10,000 rows without an index that starts with
  those columns. Only those are proposed (nothing for the application itself). A window lists
  them, missing and already there, with the number of rows and the relationships; a tick means
  "there for this run". The buttons continue the Calculate or Build you clicked: *Calculate: create
  1, drop 1* (or *Build ...*) creates the ticked missing ones with `CREATE INDEX CONCURRENTLY` (no
  write locks), named `nibptb_<table>_<columns>`, and drops unticked ones of pgTestBuilder;
  *Calculate without indexes* runs without them (the SQL goes to the Log); *Copy SQL* gives the
  statements; *Cancel* stops, nothing starts. The question comes every time a helpful index is
  missing (when all are there, for example the Build after the Calculate that created them, it
  does not), so runs with and without can be compared, unless *Don't ask again in this session*
  is ticked. While temporary
  indexes exist, *Drop temporary indexes (N)* in the bottom bar drops them at once.
  Whether the source may be changed is the DBA's decision: a login that does not own the table,
  or a standby, only gets the advice. The indexes stay until the Build is done (also failed or
  cancelled), another source is chosen or pgTestBuilder closes, and are then dropped with
  `DROP INDEX CONCURRENTLY`; indexes left by a crash are found on the next connection. They are
  never copied to the target, and the audit report lists them (*Temporary source indexes*).
  They help most with **small selections on large tables**: when a step looks up the children of
  many selected rows (e.g. 2 million contacts at 10% driving), PostgreSQL reads the whole table
  anyway and the index is not used (measured on a 10-million-row schema, 2026-11-25). To compare
  runs with and without indexes, fill in a fixed **Seed**: otherwise each run selects other rows.
  Since 1.4.1 an index is only proposed when its "down" step reads **less than 2%** of the
  table (2% itself gives no proposal): share = selected rows of the parent / all its rows, from
  the last Calculate, or estimated from the classes before the first one (driving p% -> p%, Full
  -> 100%, Follow -> the highest driving percentage). Others are not listed; when nothing helps,
  no window. The window shows per index "reads ~0.4%" ("(estimate)" before the first
  Calculate) and "last Calculate: X s in these steps", and with an empty Seed field it advises
  a fixed seed. Checked on nibsec_10m: proposals at 1% driving, none at 2% and 10%.
- **Not reached** (1.4.2): with a driving table chosen, the Tables tab works out at once (no
  database) which Follow and Parent only tables no selected row can reach, the way the
  selection walks the relationships: they get "⚠ not reached from a driving table: will get 0
  rows" in *Suggested because*, the summary line counts them, and the class filter
  "⚠ Not reached" lists them (e.g. to give them a class with *Set class for shown tables*).
- **Structure only** (1.4.2): the table is created in the target with its whole structure
  (columns, keys, indexes, checks, triggers, grants, sequences) but without rows, e.g. for
  staging, log or history tables (`tmp_%`, `his_%`) that the application needs but the test
  does not. No rows are selected, nothing is followed through it, its columns are not masked
  or sampled. Foreign keys from copied tables to it are created **NOT VALID**: the copied rows
  are not checked against the empty table, new rows are (a failure, e.g. NOT VALID on a
  partitioned table before PostgreSQL 18, is only a warning). The Preview says per child table
  "N rows point to Structure only table X: ... created NOT VALID"; the Relationships tab shows
  "not followed (Structure only)"; the audit report has the class "structure only (no rows)"
  and a row *Foreign keys NOT VALID* (`{{not_valid_fks}}`) that names them.
- **Parent only** (1.4.1): a one-way street for shared tables such as `addresses`. The table
  only gets the rows that other selected rows point to (their parents); its rows never pull in
  children, so a shared address does not bring all orders, invoices and shipments that use it.
  Its foreign keys show "not followed (parent only)" in the Relationships tab (change the class
  instead). Not for tables in the chain of the driving table (e.g. orders, invoices): that
  empties the chain.
- **Where the rows come from** (1.4.1): the Preview counts per relationship the rows each step
  adds. Driving tables: "10% chosen + 60 rows needed by other selected rows: addresses 32 ·
  orders 28"; tables with more than one source: "children of: ..." and "parents for: ...".
  A Follow table that passes rows down into a table a driving table also reaches gets the hint
  "45 rows of orders came in through addresses, not through a driving table: consider "Parent
  only" for addresses" (first in its notes).
- **About** (1.4.0): *Help → About pgTestBuilder* shows the version, the Nibbler (the animation of
  QNibbler) and where the data folder, policy, locales, audit reports and logs are.
- **Log analyser** (1.3.0): the button *Log analyser* in the Log tab (and in the question at
  closing) reads this session's detailed log, or a log file you choose, and shows: Overview
  (session, runs, errors), Where the time went per run (phases with share, the time outside the
  phases, the 20 slowest steps, time per kind of step), Tables (selection, copy, rows/s, keys,
  ANALYZE per table; sort and filter), SQL (statements per kind: count, total, average, max),
  Errors, and Compare runs (two runs side by side per phase, kind and table). *Save report*
  writes `<log>_analysis.md` and `.pdf` into `logs/`; they stay when the log itself is deleted.
- **Profiles**: one JSON file per source database and schema, loaded automatically, saved with
  *Save*. Passwords are never saved. Asks before quitting with unsaved changes.

## Performance (stage 6)

Measured in a small sandbox (2 CPU cores, 7 GB RAM, PostgreSQL 16) with pgdemo's Nibble schema,
10 % of the customers as driving table:

| Nibble size | Source rows | Selected rows | Selection | Copy | Keys/indexes/FKs | Total build |
|-------------|-------------|---------------|-----------|------|------------------|-------------|
| 100,000     | 4.7 M       | 610,539       | ~8 s      | 2.3 s | 1.2 s           | ~15 s       |
| 300,000     | 14.1 M      | 1,820,623     | ~29 s     | 5.2 s | 3.9 s           | ~40 s       |

Time grows in line with the data; no statement degrades at the larger size. In both runs every
table in the target held exactly the selected rows and all 81 foreign keys were accepted.

### Real server: PostgreSQL 18.6, Nibble at 10,000,000

471 M source rows, 10 % of the customers as driving table (seed 48715223), 61,423,164 rows
selected and copied into a schema in the same database. pgTestBuilder ran on a Mac.

| Run | Version / connection          | Selection  | Copy      | Keys/indexes/FKs | Total build |
|-----|-------------------------------|------------|-----------|------------------|-------------|
| 1   | Calculate only, first version | 1 h 05 m 50 s | –      | –                | –           |
| 2   | more memory, no UPDATE        | 29 m 41 s  | 5 m 16 s  | 4 m 12 s         | 39 m 38 s   |
| 3   | carried FK columns, other network route | 18 m 58 s | 7 m 18 s | 4 m 05 s | 30 m 29 s |
| 4   | same, wired 1 Gbit/s Ethernet | 18 m 52 s  | 4 m 34 s  | 4 m 04 s         | 27 m 25 s   |

Every run selected exactly the same 61,423,164 rows. Notes:

- The selection runs entirely on the server (only SQL text crosses the network), so its time
  does not depend on the connection. In run 4 it was: down 9 m 47 s, up 8 m 30 s, the rest
  under 30 s.
- The copy is the only part where the data passes through the machine running pgTestBuilder.
  Over 1 Gbit/s Ethernet it used about a quarter of the link (~22–25 MB/s each way): the limit
  is reading and writing on the server, not the network. On a slower route (run 3) it took
  2½ minutes longer.
- Keys, indexes and foreign key checks run on the server: ~4 minutes in every run.
- Query plans (logged for slow steps) showed two causes, fixed without any change on the source:
  - down steps used `SELECT DISTINCT` over all carried columns: a big sort or hash aggregate
    (spilling to disk) for duplicates that cannot occur. Removed: `ON CONFLICT DO NOTHING`
    already skips rows that are selected (also duplicates within one statement);
  - key tables were analyzed only at the end of a round, so steps later in the same round
    planned with "200 rows" for tables of millions (index loops instead of hash joins). A key
    table is now analyzed right after the step in which it doubled;
  - up steps first subtract the keys that are already selected (`EXCEPT`) and only look up the
    remaining ones in the parent table (an up step that finds nothing no longer scans it).
  At Nibble secure 1,000,000 (52 M rows, sandbox): selection 2 m 4 s → 1 m 35 s, the selected
  rows identical (6,770,653 rows compared, 0 differences).
- Still open: down steps that find 0 rows (children already reached another way) still join
  the whole child table before ON CONFLICT skips everything.

- The selection only checks a relationship when the table it starts from got new rows in the
  previous round (349 instead of 937 statements at 100,000).
- The key tables are analyzed after the driving rows and after the down phase, so PostgreSQL
  plans the joins with their real size (temporary tables are never analyzed automatically).
- The selection session gets more memory (this session only, no special rights needed):
  `temp_buffers = 1GB` for the temporary key tables and `work_mem = 256MB` for joins and
  DISTINCT. The build transaction on the target gets `maintenance_work_mem = 1GB` (index builds)
  and `work_mem = 256MB` (key and foreign key checks).
- The up phase no longer rewrites every selected key first (no UPDATE): the first round simply
  takes all selected rows.
- The key tables also hold the foreign key columns that the up phase needs, filled when a row
  is selected. Finding the parents then needs no second pass over the (large) child table; the
  parent table is joined by its key. (Measured: up phase 25 % faster at 14 M source rows.)
- An enforced foreign key to a unique key that contains the primary key, such as
  `(contact_id, customer_id) → (id, customer_id)`, is matched on the primary key alone.
- A key table gets new statistics (ANALYZE) whenever it has at least doubled during the
  selection.
- The Log shows every selection statement and table copy that takes 5 seconds or more, and the
  time per phase of the selection and the build:
  `Selection phases: driving + full … · down … · orphans … · up … · counts …`
  `Build phases: structure … · data copy … · keys, indexes, views … · … · analyze … · owners …`

## Requirements (macOS)

1. Go 1.25 or newer: https://go.dev/dl
2. Xcode command line tools (Fyne needs a C compiler): `xcode-select --install`
3. PostgreSQL 15 or newer for source and target (1.2.0; until 1.1.0: 18 or newer). The target
   runs the same or a newer major version than the source, because the structure is copied as
   the source describes it. Tested: 18 (real servers) and 16 (catalog queries and masking, in the
   sandbox); 15 and 17 are supported. Servers older than 18 have no NOT ENFORCED and no
   temporal foreign keys.
   The source and target checks log the product as the server reports it (`version()`, e.g.
   "Source runs PostgreSQL 18.6"; the audit report has it as *Source server*, `{{source_server}}`).
   A server that is not regular PostgreSQL (version() does not start with "PostgreSQL", or names
   a fork such as EnterpriseDB/Advanced Server, Postgres Plus, Greenplum, Postgres Pro) gets a
   warning: tables, keys, indexes, views and data are copied, product-specific objects such as
   packages and synonyms are not (1.2.1).

## Build and run

```bash
cd pgTestBuilder
go mod tidy
go run .
```

## Tests

The tests use [Ginkgo](https://onsi.github.io/ginkgo/) with the Gomega matchers (`go.mod`:
Ginkgo v2.35.0, Gomega v1.44.0, as in pgdemo and QNibbler). 147 specs in 2 suites; they need no
database and no screen, and run in well under a second:

```bash
go test ./...        # all specs
ginkgo -r -v         # the same, one line per spec (go install github.com/onsi/ginkgo/v2/ginkgo@latest;
                     # add $(go env GOPATH)/bin to PATH)
```

| File | Specs |
|---|---|
| `pgTestBuilder_suite_test.go` | the suite of package main: hooks Ginkgo into `go test` |
| `testkit_test.go` | no specs: a small shop schema in memory (13 tables, real foreign keys, columns without one) |
| `classify_test.go` | the class suggestion (Full, ★ candidates and their reasons, never Driving, Parent only or Ignore), the class labels, the selection plan (down never into Full, driving or Parent only tables, Structure only and Ignore, a foreign key that is not followed), ParsePercent and small helpers |
| `reach_test.go` | which tables can get rows: driving, down, up (also through a parent of a reached table), Parent only, virtual FKs, Ignore / Structure only on purpose, no driving table yet |
| `ddl_test.go` | foreign keys to a Structure only table: which ones, NOT VALID once, NOT ENFORCED left alone, the audit row |
| `vfk_test.go` | virtual foreign key suggestions (`_id`, plurals, real self references, no column pointing to itself, rejected and existing ones left out) and their validation; the orphan count SQL |
| `srcidx_test.go` | temporary source indexes: the share a down step reads (estimate and from the last Calculate), the 2% rule, the step time, the share text, `nibptb_` names, existing indexes, the SQL |
| `mask_test.go` | detection by name, keys, methods per column, the suggested rule (key-safe, UNIQUE, fallback), the masking plan (no rule, key groups, conflicts), Set method, Reset to suggestions and No masking; unique-safe masking, the counter, login detection |
| `profile_test.go` | profile file name, save and load, no passwords, missing / newer / old files, applying a profile to the schema (notes) |
| `logan_test.go` | the detailed log line format and durations, a log of a Calculate and a Build read back by the analyser (runs, tables, SQL, errors, report, compare), "Where the time went" |
| `internal/nibbler/*_test.go` | the About animation (as in QNibbler) |

The masked values themselves are made by SQL functions in the target database; specs for those
(and for the selection and Build against a real PostgreSQL) are planned (TODO.md).

## Packages (macOS, Windows, Linux)

```bash
cd pgTestBuilder
bash build/package.sh            # version from build/VERSION, all targets
bash build/package.sh 1.2.0      # another version
bash build/package.sh 1.2.0 mac  # only some targets: mac, windows, linux
```

The packages land in `dist/`; the version shows in the window title and in the audit reports.
Targets that cannot be built on this machine are skipped, with the reason in the summary.

| Package | Contents | Needs (on a Mac) |
|---------|----------|------------------|
| `pgTestBuilder-<v>-macos-universal.zip` | `pgTestBuilder.app` for Apple silicon and Intel, macOS 11+ | Xcode command line tools |
| `pgTestBuilder-<v>-windows-amd64.zip` | `pgTestBuilder.exe` (no console window) | `brew install mingw-w64` (or Docker/Podman with fyne-cross) |
| `pgTestBuilder-<v>-linux-amd64.tar.xz` | binary, icon, desktop entry, `install.sh` | Docker/Podman with fyne-cross; or run the script on Linux x86_64 with `gcc libgl1-mesa-dev xorg-dev` |

Each package has a `docs` folder (README, MASKING, the template example and `FIRST_START.txt`).
The logo and report template of the build folder (`audit/logo.png`, `audit/template.md`) are
included too (folder `audit_default`; in the Mac app under `Contents/Resources`). The first time
a report is written, pgTestBuilder copies them to its audit folder when that folder has none of
its own; a marker file (`.pgtb_defaults_copied`) makes sure this happens once, so a logo or
template that is changed or removed there is never overwritten. Delete the marker to get the
package's versions of missing files again.
The apps are not signed: macOS asks once for *Open Anyway* (System Settings > Privacy & Security),
Windows shows *More info > Run anyway*. Profiles, policies, locales and audit reports are kept in
the shared data folder of the computer (see *Data folder* below).

## Command line (run a saved profile)

Profiles are made and changed in the window only. On the command line a saved profile is run,
for example from cron or the Task Scheduler. `run` does exactly what Build does in the window,
with the profile as it was saved: the same selection, masking rules, seed, target and audit report.

```bash
pgTestBuilder run --profile /var/lib/pgTestBuilder/profiles/10.0.0.3_5432_nibble_nibble_core+fleet+hr.json \
                  --target ni_nibble_core,ni_nibble_fleet,ni_nibble_hr
```

- `--profile`: the profile file. Its folder sits next to `policies/` and `audit/`: the policy is
  read from there, and the audit report and a log of the run (`..._run.log`) are written there.
- `--log detailed` (1.3.0): also writes the detailed log (see the Log tab) next to the run log, as
  `..._run_detailed.log`; it is kept. `pgTestBuilder analyse <log file>` writes its analysis
  (`<log>_analysis.md` and `.pdf`) next to it.
- `--source-indexes create` (1.4.0): creates the temporary source indexes that would speed up the
  selection (only on tables the login owns) and drops them at the end of the run; without it
  (`advice`) they are only listed in the run log, with their SQL.
- `--target`: required, as a check. It must be exactly the target schema(s) saved in the profile
  (all of them, separated by commas, in any order); otherwise nothing is done.
- The profile must have a target (check it with *Target...* in the window and save the profile).
- Passwords: only from the PostgreSQL password file, the same file psql and pg_dump use. Its
  location is `PGPASSFILE`, or else `~/.pgpass` (Mac, Linux) or
  `%APPDATA%\postgresql\pgpass.conf` (Windows). There is one line per connection,
  `host:port:database:user:password`, and `*` matches anything. On Mac and Linux the file must
  be private (`chmod 600`). Lines starting with `#` are comments, which you can use as labels:

  ```
  # pgTestBuilder source
  10.0.0.3:5432:nibble:postgres:secret1
  # pgTestBuilder target
  192.168.178.140:5432:nibble:postgres:secret2
  ```

  When the target is the same database as the source, with the same login, one line serves both.
  If a line is missing, run names the connection it needs.

**Safety.** `run` stops before anything is written when:
- sensitive-looking columns have no masking rule (release check not 0);
- the masking policy changed since the profile was saved, or the profile does not record its
  policy yet (in both cases: open the profile in the window, check the rules and save it);
- `--target` differs from the profile, a target schema is a source schema, or another Build into
  the same target schemas is running (GUI or command line).

A failed or interrupted run (Ctrl-C, `kill`) rolls back: the old test schema stays as it was.
Content detection is not run by `run`; it uses the results saved in the profile.

**Exit codes**

| Code | Meaning |
|------|---------|
| 0 | done |
| 1 | the Build failed or was stopped; rolled back, the target is unchanged |
| 2 | sensitive-looking columns without masking; nothing was written |
| 3 | the masking policy changed since the profile was saved; nothing was written |
| 4 | arguments, profile, password file, connection or target check; nothing was written |

**Where the program is.** Mac: `/Applications/pgTestBuilder.app/Contents/MacOS/pgTestBuilder`;
Linux (`install.sh`): `~/.local/bin/pgTestBuilder` or `/usr/local/bin/pgTestBuilder`; Windows:
`pgTestBuilder.exe` in the unzipped folder. On Windows the output appears in a command prompt.
Under the Task Scheduler there is no console, so check the log file and the exit code there.
`pgTestBuilder help` lists the options and `pgTestBuilder version` shows the version.

**Scheduling examples** (every working day at 06:30):

- cron (Linux, Mac), `crontab -e`:
  ```
  30 6 * * 1-5  /usr/local/bin/pgTestBuilder run --profile /var/lib/pgTestBuilder/profiles/x.json --target ni_nibble_core,ni_nibble_fleet,ni_nibble_hr >/dev/null 2>&1
  ```
- systemd timer (Linux): `~/.config/systemd/user/pgtb-nibble.service`
  ```
  [Service]
  Type=oneshot
  ExecStart=%h/.local/bin/pgTestBuilder run --profile %h/pgTestBuilder/profiles/x.json --target ni_nibble_core,ni_nibble_fleet,ni_nibble_hr
  ```
  and `pgtb-nibble.timer`
  ```
  [Timer]
  OnCalendar=Mon..Fri 06:30
  Persistent=true
  [Install]
  WantedBy=timers.target
  ```
  then `systemctl --user enable --now pgtb-nibble.timer`. A failed run shows in
  `systemctl --user status pgtb-nibble`.
- launchd (Mac): `~/Library/LaunchAgents/nl.nibble-it.pgtb-nibble.plist` with `ProgramArguments`
  = the program path, `run`, `--profile`, the file, `--target`, the schemas, and a
  `StartCalendarInterval` (Hour 6, Minute 30, Weekday 1-5); load it with
  `launchctl load ~/Library/LaunchAgents/nl.nibble-it.pgtb-nibble.plist`.
- Task Scheduler (Windows): *Create Basic Task*, action *Start a program*: `pgTestBuilder.exe`
  with the arguments `run --profile C:\Users\robert\pgTestBuilder\profiles\x.json --target ...`.
  Run it under the user whose `%APPDATA%\postgresql\pgpass.conf` has the passwords.

## Files

| File           | Contents                                                        |
|----------------|-----------------------------------------------------------------|
| `main.go`      | Starts the app, or the command line (`run`)                     |
| `cli.go`, `cli_pg.go` | Command line: `run` a saved profile (checks, Build, report, exit codes) |
| `passfile.go`  | Reads the PostgreSQL password file (.pgpass) for `run`          |
| `console_windows.go`, `console_other.go` | Windows: output of `run` in the command prompt (other systems: nothing to do) |
| `checks.go`    | Check results and server info (source and target checks)       |
| `policychange.go`, `policydiff.go` | Policy change check on loading a profile; changed suggestions after Detect |
| `ui.go`        | Main window, connection status, profile bar, log                |
| `ui_login.go`  | Source and target login popups                                  |
| `ui_tables.go` | Tables tab (classification list)                                |
| `ui_relations.go` | Relationships tab: real FKs, virtual FKs, orphans, suggestions |
| `graph.go`     | Relationships as followed: real FKs + virtual FKs              |
| `vfk.go`       | Virtual FKs: validation, orphan query, naming suggestions       |
| `selection.go` | The selection algorithm (SQL per step, down / prune / up)       |
| `ui_preview.go`| Preview tab and the Calculate button                            |
| `ddl_sql.go`   | Catalog queries for the structure copy                          |
| `ddl.go`       | Generates the target DDL (StructurePlan)                        |
| `build.go`     | Runs the DDL: savepoints, retries, warnings                     |
| `ui_build.go`  | Structure SQL dialog and the Build button                       |
| `transform.go` | Hook for changing data during the copy (Transformer)            |
| `mask.go`      | Masking engine: decisions per column, SQL functions, Build key  |
| `mask_nl.go`   | Built-in NL dictionaries (names, streets, cities, banks)        |
| `mask_locales.go` | Built-in DE and UK dictionaries, company words and legal forms, country spellings |
| `audit.go`     | Masking audit report (text, Markdown with optional template, JSON) |
| `auditdefaults.go` | Copies the shipped logo and report template to the audit folder once |
| `version.go`   | Version (set by build/package.sh) and the embedded app icon      |
| `Icon.png`     | App icon (1024×1024)                                            |
| `build/`       | `package.sh` (packages), `VERSION`                              |
| `mdpdf.go`     | Markdown → PDF for the audit report (standard library only)     |
| `mdpdf_widths.go` | Font widths for the PDF                                       |
| `policy.go`    | Masking policy (default policy, load/save) and the method list  |
| `locales.go`   | Locale files: word lists of NL, DE, UK and new locales with format patterns |
| `detect.go`    | Masking detection: by name, by content (detectors), key columns |
| `ui_masking.go`| Masking tab                                                     |
| `conn.go`      | Connection settings                                             |
| `pg.go`        | Database code: connect, source/target checks, reading the catalog |
| `catalog.go`   | In-memory model of the schema (tables, columns, FKs)            |
| `catalog_sql.go` | Catalog queries                                               |
| `classify.go`  | Suggested classification and reasons                            |
| `profile.go`   | Load / save profiles                                            |
| `datadir.go`   | The data folder (shared per computer, start folder, home folder), file rights, OS user |
| `dlog.go`, `ui_dlog.go` | Detailed log: file writer, SQL tracer, "Where the time went"; checkbox, button and question at closing |
| `logan.go`, `ui_logan.go` | Log analyser: reading a detailed log, the views, the report; its window |

## Data folder (1.2.0)

Profiles, the masking policy, locales and audit reports belong to the installation, not to one
user: every user of pgTestBuilder on a computer works with the same `profiles/`, `policies/`,
`locales/` and `audit/` (profiles never contain passwords; each user keeps his own `.pgpass`).
They are in one shared data folder per computer:

| System | Data folder |
|---|---|
| macOS | `/Users/Shared/pgTestBuilder` |
| Windows | `C:\ProgramData\pgTestBuilder` (`%ProgramData%`; a hidden folder in Explorer) |
| Linux | `/var/lib/pgTestBuilder` |

- The program creates the folder where the system allows it (macOS, Windows).
- **Linux: `sudo ./install.sh`** installs in `/usr/local` and creates `/var/lib/pgTestBuilder`.
  The user who runs sudo becomes the owner and **his primary group the group** of the data
  folder and of pgTestBuilder's files in `/usr/local` (mode 2775 with setgid, so new files get
  that group; with `setfacl` also a default ACL). Every member of that group (e.g. the PostgreSQL
  admins) can then use and change the shared profiles, policy, locales and reports; add users
  with `usermod -aG <group> <user>`. An existing folder is left as it is. Without sudo,
  `install.sh` installs in `~/.local` for one user, without a shared folder.
- **Write access is otherwise up to the customer**: the program never changes the rights of
  existing files. In the shared folder it creates folders as 775 and files as 664 and uses
  umask 002 for itself (Linux, macOS), so its own new files stay group-writable whatever the
  login umask. Files created by hand follow the user's umask (use 002, or the ACL above). On
  Windows, give the users *Modify* on `C:\ProgramData\pgTestBuilder` (by default a file made by
  one user can only be read by the others).
- When the shared folder cannot be used (Linux without the folder, no write access), the folder
  `pgTestBuilder` in the user's home folder is used, and the Log says why and what to do.
- **Development and USB stick**: started from a folder that already has `profiles/` or
  `policies/` (e.g. `cd /Volumes/ClaudeData/pgTestBuilder && ./pgTestBuilder`), that folder is
  used, as before 1.2.0. Older installations that kept their data in `~/pgTestBuilder` get a hint
  in the Log to move it to the shared folder.
- The Log starts with `Data folder: … (why); OS user …`; the **Data folder** button (profile
  bar) opens it. There is no button to switch to another folder.
- **Two users, one profile**: when you save a profile that someone else saved after you loaded
  it, pgTestBuilder asks before overwriting it (No: nothing is saved).
- The audit report says who ran the Build (`Run by: <OS user>`, `{{os_user}}` in a template);
  the Build log and the command-line log too.
- The command line uses the folder of the profile it runs (`--profile`), as before.

## Profiles

Saved in `profiles/` in the data folder (above).
File name: `host_port_database_schema.json`; for several schemas the names are joined with `+`
after their common prefix (`host_port_database_nibent_core+fleet+hr.json`).



## License

pgtestbuilder is open source, under the [GNU General Public License v3.0](LICENSE).
