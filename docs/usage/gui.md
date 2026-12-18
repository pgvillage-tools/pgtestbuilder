# Using the window

What the window does, tab by tab. Masking has its own page: [Masking](masking.md).

!!! tip "The tool suggests, the DBA decides"
    pgTestBuilder proposes classes, relationships, masking rules and indexes; nothing is applied
    without your choice. Choose wisely.


- **Source login** popup at startup (with schema), checks: PostgreSQL 15+, schema exists,
  USAGE and SELECT rights, TEMP right (needed later for selecting rows).
- **Checks window** (1.5.0): warnings and errors first; the passed checks are folded into one line
  (*Show all* unfolds them). When every check passed there is no window: the status line says
  so. The Log always has every check in full.
- **SSL** (1.5.0, both logins): a new login to a network host starts at SSL mode *verify-full*
  (encrypted, and the server's certificate and name checked); `localhost`, `127.0.0.1` and `::1`
  start at *prefer*. The mode follows the host until you choose one yourself; a saved profile
  keeps its own mode. *CA certificate* (`sslrootcert`, empty = the computer's trust store),
  *Client certificate* and *Client key* are paths, saved in the profile (no secrets). Any mode
  that does not verify a network server (*disable*, *prefer*, *require*, *verify-ca*) is allowed,
  but gives a ⚠ line in the checks and the Log, and the audit report shows per connection the
  SSL mode, whether it was encrypted (TLS version) and whether the server was verified.
- **Superuser** (1.5.0, both logins): a login that is a superuser can read and change
  everything on the server, so a mistake has no limit. After the checks a window warns, with
  *Continue as superuser* (your decision: recorded in the Log and in the audit report, row
  *Logins*), *Show example script* and *Cancel*. The script, filled in with your database and
  schema names, creates one login (`pgtestbuilder`) with only the rights pgTestBuilder needs:
  read the source schemas (CONNECT, TEMP, USAGE, SELECT), create the target schemas (CREATE) and
  own them; optionally `pg_control_system()` to identify the server. The same role name on a
  separate target server, because the copied objects get the source login as owner. It holds
  no password (`\password`); review it and run it as a superuser with psql.
- **Target login** ("Target..." button). The default schema name follows the database typed in
  the form: in the **source database** it must differ from the source (`ni_{source schema}`, also
  for every schema of a set); in **another database** the source names are
  kept. It changes along when you change host, port or database, until you type a name yourself.
  On connecting, the servers are compared (not the typed names, so `localhost` and `10.0.0.3` for
  the same server are caught too): when the target is the source database and a name equals a
  source schema, pgTestBuilder offers names with `ni_` instead of only refusing. Checks:
  PostgreSQL 15+ and at least the source's major version, not the source schema itself, name ≤ 63 characters, schema exists / may be
  created / may be dropped, role of the source login exists and may become owner.
  - **Identity** (1.5.0): source and target are identified by the cluster's `system_identifier`
    and the database OID (the same after a restart or a failover to a standby), shown in the
    checks and the audit report. When the login may not run `pg_control_system()` the cluster
    cannot be identified: source and target then count as possibly the same database, so the
    target schema names must differ from the source's.
  - **Environment label** (1.5.0): a DBA can label a database, e.g.
    `ALTER DATABASE nibble SET pgtestbuilder.environment = 'production'`; the label shows in the
    checks, and a database labelled `production` is refused as target.
  - **Registered test targets** (1.5.0, optional): when `targets.json` exists in the data folder
    (see [Profiles and the data folder](profiles.md#registered-test-targets)), only the targets it
    lists are accepted.
  - **Objects in other schemas** (1.5.0): when the target schema exists, the check lists the
    objects in other schemas that depend on it (views, foreign keys, column defaults, functions,
    triggers, policies, partitions) and would be dropped by `DROP SCHEMA ... CASCADE`.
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
- **Release check in the Build confirmation** (1.5.0): masking problems are listed there, with
  *Fix first* or *Build* with a typed reason; see [Masking](masking.md).
- **Build safety** (1.5.0): the Build confirmation says whether objects in other schemas depend on
  the target. When they do, it lists them, and *Build* only drops them too with a typed reason;
  the reason, the OS user and the objects go into the Log and the audit report (*Objects in other
  schemas dropped*). Inside the Build transaction, before anything is dropped, everything is
  checked again on the Build's own connections: the same source and target cluster and database
  as checked, the target not a source schema and not labelled production, registered when
  `targets.json` exists, and no objects in other schemas beyond the ones accepted (new ones stop
  the Build; *Build* again lists them all). Every target schema gets its own lock, taken before
  the source is read, so a second Build into any of the same schemas (also with an overlapping
  set, GUI or command line) stops at once; a target schema that another session keeps busy stops the Build after 30 seconds instead
  of waiting. In every case nothing is changed.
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
    source, so unmasked values never leave the source server (see [Masking](masking.md)).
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
  Never in it (1.5.0, exactly): sampled values, passwords, the Build key, query parameter values
  (only counted); of a database error the Detail and Where fields (they can hold values, e.g.
  "Key (email)=(...)"), and in a data-exception message (SQLSTATE class 22) the quoted value
  ("…"); of functions, views, triggers, rules and policies copied from the source only the first
  line ("body 1.4 KB not logged"). The same filter applies to the Log, the run log and the audit
  report.
- **Diagnostic logging** (1.5.0): the tick box *Diagnostic: include error details and full SQL*
  in the Log tab, off at every start, asks to confirm and then writes a separate file
  `..._DIAGNOSTIC.log` with everything, also what the filter above leaves out: it **can contain
  data values**. Only you can read it (0600, also in the shared folder); its first line says
  "do not share". The Log says *Diagnostic logging on (by user)*, the audit report of a Build
  made with it says *Diagnostic logging was on: file*. At closing the same question as for the
  detailed log (default: delete). The log analyser's saved report is filtered as a normal log.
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
- **User manual**: *Help → User manual* opens this documentation in the browser, as it was
  for this version: the pages are built into the program and written to the cache folder of
  the user when you open them (nothing from the internet). *Help → Masking* and *Help →
  Command line* open those pages directly; *Help → Documentation site* opens the site
  (latest version), and every page links to its online version.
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
