# Design

Desktop tool (Go + Fyne, same style as pgdemo) that copies a **referentially sane subset**
of a PostgreSQL schema into a new schema, for building test databases.

Status (version 1.4.3, 2026-12-11): all 6 stages of this design built and tested (up to 14 million
source rows, see [Performance](performance.md)). Built since, on top of this design: masking of personal
data with an audit report ([Masking design](masking-design.md)), the command line (`run`), packages for macOS, Windows and
Linux, locale files and a shared data folder per computer (see section 13). Open work is in `TODO.md` in the repository.

---

## 1. Goals

- The user picks **driving tables** and a percentage; the tool selects that share of rows and
  everything that belongs to them.
- The copy is **always referentially consistent** – except where the user explicitly ignores a table.
- The target schema gets **100 % of the schema objects** (structure), plus the selected data.
- Data flows **through the tool**, so data can be transformed (masked) later.
- All choices are saved in a **profile** per source database.

Non-goals: creating databases, roles or extensions. (Data masking was a non-goal of the first
version; it is built now, see [Masking design](masking-design.md).)

---

## 2. Connections

| | Source | Target |
|---|---|---|
| When | Login popup at startup | "Target..." button on the main page |
| Fields | host, port, database, user, password, SSL mode, **schema** | same + **target schema** |
| Default schema | – | other database: the same name; same database: `ni_{source schema}` (editable; never the source schema) |
| Rights needed | read the schema + create TEMP tables | create objects in target DB, own the target schema objects, may `SET ROLE`/`ALTER OWNER` to the source login user |
| Version | PostgreSQL 15+ (until 1.1.0: 18+) | PostgreSQL 15+, and at least the source's major version |

- Main page shows two status lines: `Source: user@host:port/db  schema` and
  `Target: user@host:port/db → ni_schema`, each with a "Change..." button.
- Passwords are **never saved**; the rest is remembered per profile.
- Checks when the target connects:
  - refuse when target = source (same server, database and schema);
  - PostgreSQL version ≥ 18 on both sides;
  - target login may create objects and may give ownership to the source login user;
  - the role with the source login name exists on the target server;
  - target schema name ≤ 63 characters (warn, never truncate silently).

---

## 3. Table classification

Every table in the source schema gets one class:

| Class | Meaning |
|---|---|
| **Full** | Copy all rows (lookup / reference tables) |
| **Driving X %** | Copy X % of the rows; the start of the selection |
| **Follow** | Rows are copied because they belong to (child) or are needed by (parent) selected rows |
| **Parent only** | Only the rows that other selected rows point to (parents); never gets children of selected rows (1.4.1, never suggested) |
| **Structure only** | Created in the target with its whole structure, no rows; foreign keys to it from copied tables are created NOT VALID (1.4.2, never suggested) |
| **Ignore** | Never copied – no structure, no data |

### Suggestion (the tool proposes, the user decides)

1. **Full**: small tables whose outgoing FKs point only to other Full tables (or that have no
   relationships at all). "Small" is relative: ≤ max(100 rows, 1 % of the largest table).
   A fixed limit does not work – on Nibble size 1 000, `products` (500 rows) would wrongly become Full.
2. **Driving candidates**: tables with incoming FKs that have **at most one required (NOT NULL)
   outgoing FK** to a non-Full table (FKs to Full tables, self references and nullable FKs are
   not counted). Candidates are marked ★ and listed first, ranked by the number of tables that
   refer to them. They are **not** pre-selected: the user ticks which ones drive and sets the %.
3. **Follow**: everything else (the default).

Each suggestion shows its reason, e.g. *"5 rows, 9 tables refer to it"* or
*"★ 1 required parent (addresses), 5 tables refer to it"*. The user can change every class.
"Reset to suggestion" restores the proposal.

Checked against Nibble (sizes 1 000 and 10 000, same result):

- Full: currencies, countries, regions, units_of_measure, customer_segments,
  product_categories, price_lists, app_settings (+ exchange_rates at the larger size).
- ★ candidates in rank order: employees (10 tables refer to it), addresses (7), products (6),
  customers (5), warehouses, customer_contacts, suppliers, departments, tickets.
- The ranking cannot tell a *business* driving table (customers, products) from a *shared
  parent* (employees, addresses): based on FKs alone they look the same. That is why candidates
  are only marked, and the user picks the driving tables.

---

## 4. Relationships

Selection follows these edges:

- **Real foreign keys** from the catalog (incl. composite, to UNIQUE columns, self references).
  - A real FK can be marked **"do not follow"** (it is still created in the target).
  - `NOT ENFORCED` FKs (PG 18) are followed unless marked "do not follow" (an older source has none).
  - Temporal FKs (`PERIOD`, PG 18) are copied in the structure; selection handles them as a special case.
- **Virtual foreign keys** defined by the user:
  - child table + columns → parent table + columns (multi-column allowed);
  - optional **condition** on the child, e.g. `entity_type = 'customer'` (polymorphic tables);
  - checks on creation: column types match, parent columns unique (warn otherwise);
  - **orphan count** in the source; per virtual FK the user chooses what to do with orphans:
    *leave out* / *copy anyway* / *set NULL*;
  - **suggestions** from naming: `customer_id` without FK + table `customers(id)`;
  - not created in the target.

---

## 5. Selection algorithm

Runs in **one source transaction**: `BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY`
(one consistent snapshot). PostgreSQL allows *writing* temp tables in a read-only transaction,
but not *creating* them, so the temp tables are created just before the transaction starts.

1. For each copied table create `TEMP TABLE sel_<n> (<primary key columns>, via, gen)`.
   Tables without a primary key use `ctid` (stable within the snapshot), partitioned ones `tableoid, ctid`.
2. **Full** tables: all keys.
3. **Driving** tables: X % of the keys, ordered by `hashtextextended(key, seed)`, so the same
   seed gives the same subset regardless of the physical row order.
4. **Down**: from driving rows (and rows reached downward) add **children** along followed FKs
   and virtual FKs. Repeat until nothing new is added. Down never adds rows to **Full**,
   **Parent only** or **driving** tables (a driving table keeps its percentage; otherwise a cycle such as
   departments ↔ employees would pull in everything).
   Then orphans of virtual FKs with *leave out* are removed.
5. **Up**: for every selected row add the **parents** it needs (FKs and virtual FKs, recursively,
   incl. self references and cycles). Rows added in this step are **never followed down**.
6. (No extra round needed: rows added upward are never followed down.)
7. Show the result per table before copying:
   `customers 100 (10 % + 0) · sales_orders 287 · addresses 412 · products 132 (25 % + 7 required)`.

Rules:

- A required parent is **always** pulled in, even if that puts a driving table above its
  percentage (reported as "+ n required"). Default; a strict mode may follow later.
- Optional (nullable) FK whose parent is not selected: parent is pulled in (consistent with the rule above).
- A real FK marked **do not follow** selects no children, but its parents are still pulled in,
  because the FK is created in the target. A NOT ENFORCED FK that is not followed is skipped.
- **Ignore wins**: rows pointing to an ignored table are copied unchanged; the FK to that table is
  not created; the tool shows a notice listing the affected FKs but does not block.

Temp tables disappear when the session ends.

---

## 6. Target build (all in one target transaction)

1. **Confirm**: show what exists in the target schema (*"36 tables, 4 views, 47 645 rows will
   be dropped"*) and objects elsewhere that depend on it; the user types the schema name.
2. `DROP SCHEMA <target> CASCADE; CREATE SCHEMA <target>;`
3. Types (enum, composite, domain), sequences, functions/procedures, tables
   (columns, identity, defaults, generated columns – virtual ones are not loaded, partitioning).
4. **Load data** (see 7).
5. Primary keys, unique / check / exclusion constraints, named NOT NULL constraints (PG 18).
6. Indexes.
7. Foreign keys (except to ignored tables), incl. NOT ENFORCED and temporal FKs.
8. Views and materialized views in dependency order (views on ignored tables are skipped with a warning).
9. Triggers, rules, row-level security policies, statistics objects.
10. Row level security is switched on after the data (COPY into a table with forced RLS is refused).
11. Comments and grants, sequences set to the source's current values, `REFRESH MATERIALIZED VIEW`, `ANALYZE`.
12. Owner of all objects → **the source login user** (last: ANALYZE and REFRESH need the owner's rights).
13. Commit. On error or Cancel: rollback – the target stays as it was.

- Every statement runs in a **savepoint**; a statement that fails because something it needs
  does not exist yet is retried after the others, until nothing changes (no hand-written
  dependency sort). Objects that depend on ignored tables are skipped with a warning.
- PostgreSQL always qualifies the table in index, trigger, rule and statistics definitions,
  and `'schema'::regnamespace` refers to the schema itself: both are pointed to the target.
- Definitions come from the catalog (`pg_get_indexdef`, `pg_get_constraintdef`,
  `pg_get_viewdef`, `pg_get_functiondef`, `pg_get_triggerdef`, …); table DDL is built from
  `pg_attribute` etc. No dependency on `pg_dump`.
- The **schema name is rewritten** (source → target) in all definitions, with a small SQL lexer
  (1.5.0, `sqllex.go`): identifiers (plain and quoted), literals (`'…'`, `E'…'`, `$$…$$` and
  `$tag$…$tag$`, function bodies lexed again as code) and comments (`--`, nested `/* */`) are told
  apart. Only an identifier *src* followed by `.` is replaced; literals only in `SET search_path`
  and `'src'::regnamespace`; comments never. `IF v_app = 'nibble'` therefore keeps its meaning.
  Afterwards every copied function, view, trigger, rule and policy is checked: what still
  mentions a source schema (a literal, a name in another context), and functions with dynamic
  SQL (`EXECUTE`, `format(`, `quote_ident(`, `dblink`), whose schema names cannot be rewritten,
  are warnings in the Log, the Structure SQL window and the audit report (*Definitions to
  review*). In the source database such code can still reach the source schema: the DBA checks
  them; they are not a release-check problem.
- Anything **outside the schema** (extensions, roles, other schemas) is ignored: not checked,
  not created. Missing things make the copy fail with a clear error and a rollback.

---

## 7. Data flow and transformations

```
source ── COPY (SELECT t.* FROM t JOIN sel_t USING (pk)) TO STDOUT ──▶ pgTestBuilder
       ──▶ transform step (per table, per column) ──▶ COPY FROM STDIN ──▶ target
```

- Streaming in batches; never a whole table in memory.
- The transform step is an interface (`Transformer`); without masking rules rows pass through
  unchanged.
- **Masking** (built, see [Masking design](masking-design.md)) uses this step: the masked columns are computed in the
  source session by SQL functions in the `COPY (SELECT ...)`, with a random key per Build. A
  masked key column gets a deterministic one-to-one mapping that is applied to every FK that
  points to it (key groups); unique columns stay unique.

---

## 8. Profiles

- One JSON file per source database in `profiles/` of the data folder (since 1.2.0 one shared
  folder per computer for every user, see [Data folder](../usage/profiles.md#data-folder)),
  e.g. `profiles/home.dutchdba.nl_5432_rdls_nibble.json`.
- Readable, can be copied or kept in git. **No passwords.**

```json
{
  "version": 1,
  "source": { "host": "localhost", "port": "5432", "database": "postgres",
              "user": "postgres", "sslmode": "prefer", "schema": "nibble" },
  "target": { "host": "localhost", "port": "5432", "database": "test",
              "user": "postgres", "sslmode": "prefer", "schema": "ni_nibble" },
  "seed": 42,
  "tables": {
    "currencies":  { "class": "full" },
    "customers":   { "class": "driving", "percent": 10 },
    "products":    { "class": "driving", "percent": 25 },
    "attachments": { "class": "follow" },
    "app_settings":{ "class": "ignore" }
  },
  "virtual_fks": [
    { "name": "attachments_customer",
      "child": "attachments", "child_columns": ["entity_id"],
      "parent": "customers",  "parent_columns": ["id"],
      "condition": "entity_type = 'customer'",
      "orphans": "leave_out" }
  ],
  "do_not_follow": ["customers_account_manager_id_fk"],
  "policy": "default",
  "locale": "NL",
  "column_rules": {
    "customers.email": { "method": "fake_email" },
    "customers.name":  { "method": "fake_company" }
  }
}
```

The profile also records the policy its rules were saved with (`policy_fingerprint`,
`policy_suggestions`) and the results of content detection (`detected`, `detected_at`, never
values); see [Masking design §2](masking-design.md#2-policy-and-profile).

---

## 9. Screens

```
┌ pgTestBuilder ───────────────────────────────────────────────────────────────┐
│ Source: postgres@localhost:5432/postgres  schema nibble        [Change...]   │
│ Target: postgres@test:5432/test → ni_nibble                    [Target...]   │
│ Profile: nibble.json   Seed: [42]        [Load] [Save] [Reset to suggestion] │
├─[Tables]─[Relationships]─[Preview]─[Masking]─[Log]────────────────────────────┤
│ Table              Rows   In  Out  Class        %    Suggested because        │
│ currencies            4    9    0  [Full    ▾]       5 rows, 9 tables refer… │
│ customers         1 000    5    5  [Driving ▾]  10   only lookups, 5 incoming │
│ sales_orders      3 000    4    6  [Follow  ▾]                                │
│ app_settings          5    0    0  [Ignore  ▾]                                │
├───────────────────────────────────────────────────────────────────────────────┤
│ ▓▓▓▓▓▓▓▓░░░░░░  Selecting: sales_orders …     [Calculate] [Cancel] [Build ▶] │
└───────────────────────────────────────────────────────────────────────────────┘
```

- **Tables**: sortable/filterable list, class per table, percentage per driving table, reason.
- **Relationships**: real FKs (with "do not follow" checkbox), virtual FKs (add / edit / delete,
  orphan count, suggestions to accept or reject).
- **Preview**: result of *Calculate*: rows per table, "+ n required", notices (ignored tables that
  break FKs, skipped views).
- **Masking**: detection, a method per column, locale, *Detect*, *Apply suggestions*, *Preview*,
  *Reload policy*, *New locale...* ([Masking design §7](masking-design.md#7-screens)).
- **Log**: same as pgdemo, with a filter, *Copy* and *Export log...*.
- **Build**: confirmation (type schema name), then structure + data with progress bar; Cancel =
  rollback; afterwards the audit report (PDF and more) with *Open PDF report*.

---

## 10. Code layout

| File | Contents |
|---|---|
| `main.go` | Start: the window, or the command line (`run`) |
| `ui.go`, `ui_login.go`, `ui_tables.go`, `ui_relations.go`, `ui_preview.go`, `ui_build.go`, `ui_masking.go` | Screens and dialogs |
| `conn.go`, `pg.go`, `checks.go` | Connection settings, connecting, source and target checks |
| `catalog.go`, `catalog_sql.go` | Read tables, columns, keys, FKs and all objects from the source |
| `classify.go` | Suggested classification + reasons |
| `graph.go`, `vfk.go` | Relationships as followed; virtual FKs: checks, orphans, naming suggestions |
| `selection.go` | Temp tables and the selection algorithm |
| `ddl.go`, `ddl_sql.go`, `build.go` | Target DDL, schema-name rewrite, the Build with savepoints and retries |
| `transform.go` | Transform interface (pass-through or masking) |
| `mask.go`, `mask_nl.go`, `mask_locales.go`, `locales.go` | Masking engine and SQL functions; built-in word lists; locale files |
| `policy.go`, `policychange.go`, `policydiff.go`, `detect.go` | Masking policy, policy and Detect changes, detection |
| `audit.go`, `auditdefaults.go`, `mdpdf.go`, `mdpdf_widths.go` | Audit report (text, Markdown, PDF, JSON), shipped logo and template |
| `cli.go`, `cli_pg.go`, `passfile.go`, `console_*.go` | Command line `run`, .pgpass |
| `profile.go`, `datadir.go` | Load / save JSON profiles; the shared data folder |
| `version.go`, `build/` | Version and icon; `package.sh` and `VERSION` for the packages |

Go module with Fyne 2.8.2 and pgx 5 (same as pgdemo). [Building](../developer/building.md#files) lists every file.

---

## 11. Build stages

1. Connections (source + target popups and checks), catalog reading, **Tables** tab with suggested classification, profiles.
2. Relationships tab: real FKs, virtual FKs, orphans, suggestions.
3. Selection algorithm + **Preview**.
4. Target build: DDL for all schema objects, ordering, schema-name rewrite, owner.
5. Data copy (streaming, transform hook) + full Build with confirmation and rollback.
6. Tests against pgdemo's **Nibble** schema: every FK valid, percentages, cycles, ignore cases.

Built after these stages: masking M1–M5 ([Masking design §9](masking-design.md#9-build-stages)), audit report with template and PDF,
command line, packages, releases 1.0.0 (2026-11-16), 1.0.1 and 1.1.0 (2026-11-18), 1.2.0
(2026-11-19), 1.2.1 (2026-11-23), 1.3.0 and 1.4.0 (2026-11-25), 1.4.1 (2026-11-27), 1.4.2 and 1.4.3 (2026-12-11).

## 12. Open points for later

- Strict-percentage mode (drop children instead of pulling in parents).
- Partitioned tables: copy per partition or via the parent.
- Very large sources: progress estimates, batching of the selection.
- Certificates for the command line, EDB Postgres Advanced Server as source: see `TODO.md`.
  (Refreshing an existing test schema was decided against: a refresh is a regular full Build.)

---

## 13. Added after the first design

| Part | Where described |
|---|---|
| Masking: policy, detection by name and content, methods per column, key groups, locales NL / DE / UK, Type4Type and fallback method, preview | [Masking design](masking-design.md) |
| Locale files (`locales/`): word lists of NL, DE, UK; new locales with format patterns; *New locale...* | [Masking design §5](masking-design.md#5-locale-in-layers) |
| Audit report after every Build: text, Markdown (own template and logo), PDF, JSON, release check | [Masking design §8](masking-design.md#8-audit-report) |
| Command line: `pgTestBuilder run --profile <file> --target <schemas>`, passwords from .pgpass, exit codes 0–4 | [Usage](../usage/gui.md) |
| Several schemas as one source, target names with `ni_` in the same database | [Usage](../usage/gui.md) |
| Packages for macOS (universal), Windows and Linux; `build/VERSION` | [Usage](../usage/gui.md) |
| Shared data folder per computer (profiles, policy, locales, audit for every user), warning when a profile was saved by someone else, OS user in the report (1.2.0) | [Data folder](../usage/profiles.md#data-folder) |
| PostgreSQL 15 and newer for source and target; target at least the source's major version (1.2.0) | [Installation](../installation.md#postgresql) |
| Tables tab: name patterns (`his_%`) and *Set class for shown tables...* (1.2.0) | [Usage](../usage/gui.md) |
| *Detect* on large schemas: ignored and empty tables skipped, text read up to 4,000 characters, a failing table skipped (1.2.0) | [Masking design §3](masking-design.md#3-detection-the-tool-suggests-the-dba-decides) |
| Schema list without empty schemas; relationship suggestions with an ignored table left out (1.2.0) | [Usage](../usage/gui.md) |
| Server product (`version()`) in the checks and the audit report, warning for PostgreSQL forks such as EDB (1.2.1) | [Installation](../installation.md#postgresql) |
| Detailed log: every SQL statement (pgx tracer), Build step, copy and selection step with its duration, "Where the time went" per run; a file per session in `logs/`, `run --log detailed` (1.3.0) | README.md: Detailed log |
| Log analyser: per run phases, slowest steps, kinds, tables, SQL kinds, errors, two runs compared; report as .md and .pdf; `pgTestBuilder analyse` (1.3.0) | README.md: Log analyser |
| Fewer round trips: EXPLAIN in advance only for selection steps on tables above 100,000 rows (else afterwards, for a slow step); one call per Build step (savepoint, statement, release); no ANALYZE of key tables below 1,000 rows in the full passes (1.3.0) | `TODO.md`: 1.3.0 |
| Temporary source indexes: missing FK indexes for the "down" steps on child tables above 10,000 rows, created only with approval (CREATE INDEX CONCURRENTLY, `nibptb_`), dropped after the Build; never copied; `--source-indexes create` (1.4.0) | [Usage](../usage/gui.md) |
| About window with the Nibbler animation (`internal/nibbler`, shared with QNibbler), Help menu (1.4.0) | [Usage](../usage/gui.md) |
| Table class *Parent only*: no "down" steps into the table, only its rows as parents of selected rows (1.4.1) | [Usage](../usage/gui.md), section 3 |
| Where the rows come from: rows per relationship in the Preview, hint "consider Parent only" (1.4.1) | [Usage](../usage/gui.md) |
| Table class *Structure only*: created empty, foreign keys to it NOT VALID (1.4.2) | [Usage](../usage/gui.md) |
| Masking tab: Set method for shown columns, Reset to suggestions, No masking for shown columns (1.4.2) | [Usage](../usage/gui.md) |
| Reachability check on the Tables tab: Follow / Parent only tables no driving table reaches (1.4.2) | [Usage](../usage/gui.md) |
| Ginkgo tests: 138 specs without a database (1.4.2), 147 (1.4.3) | [Testing](../developer/testing.md) |
| Unique-safe masking on UNIQUE columns, the counter option, fake_username (1.4.3) | [Masking design §4](masking-design.md#4-methods) |
| Temporary source indexes only below a 2% share of the child table, from the last Calculate or estimated from the classes; share and step time in the window (1.4.1) | [Usage](../usage/gui.md) |
| Safety of the target (code review 2026-12): identity by cluster system_identifier and database OID, checked again inside the Build transaction; environment label (production refused); registered test targets (targets.json); objects in other schemas listed and only dropped with a reason (GUI) or --drop-dependents (CLI, exit code 5); one advisory lock per target schema and a 30-second lock wait for the DROP; the role check on PostgreSQL 15 (1.5.0) | [Usage](../usage/gui.md), [Command line](../usage/cli.md) |
