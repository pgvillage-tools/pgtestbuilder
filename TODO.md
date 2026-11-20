# TODO – pgTestBuilder

Status of 2026-11-19. pgdemo has its own TODO (`pgdemo/TODO.md` on the stick).

## Open

1. **Certificates for the command line** (future)
   Log in with a client certificate instead of a password (sslmode, sslcert, sslkey,
   sslrootcert in the profile: only paths, no secrets).

2. **Unique-safe `fake_company`** (optional)
   UNIQUE columns with company names (e.g. `lease_companies.name`) now get `key_map`, which
   gives format-preserving gibberish ("Cwmlsepdv Rrbmi G.X."). A unique-safe `fake_company`
   would give realistic names there too.
   Parked 2026-11-18. Options discussed: (A) a keyed code in the name ("Jansen Bouw 7C3E91
   B.V.", needs a long code to be safe); (B, preferred) number only the duplicates within the
   copied table with a window function, ordered by the original ("Jansen Bouw B.V.", "Jansen
   Bouw 2 B.V."): realistic and guaranteed unique, but the same company can get another number
   in another table. Open: A or B, number before or after the legal form.

**Next release: pgTestBuilder 1.2.1** (`build/VERSION` is 1.2.1, work started 2026-11-19;
1.2.0 is frozen and unchanged in `releases/pgTestBuilder/1.2.0/`). In it so far:
- **Detect summary counts skipped tables** (built 2026-11-19, tested by Robert on nibsecm with the locked ptb_slow_test: "0 tables (0 columns) sampled, 1 skipped (error)"): when tables could
  not be sampled (error, timeout), the summary line says so: "0 tables (0 columns) sampled,
  1 skipped (error) in 1m0.167s; ...". Without failed tables the line is unchanged.
- **Server product in checks and report, warning for forks** (built 2026-11-19, still to check):
  the source and target checks log version() up to " on " ("Source runs PostgreSQL 17.2
  (EnterpriseDB Advanced Server 17.2.0)"); a server that is not regular PostgreSQL (version()
  does not start with "PostgreSQL", or names EnterpriseDB, Advanced Server, Postgres Plus,
  Greenplum, Postgres Pro) gets a warning that product-specific objects are not copied.
  Distribution builds (Debian, Ubuntu) count as regular. The audit report has a "Source server"
  row ({{source_server}}). Tested in the sandbox: the text rules on 8 version() examples, including
  the real one of Robert's EDB server ("PostgreSQL 15.20 (EnterpriseDB Advanced Server 15.20.0)
  on x86_64-pc-linux-gnu, ...": product shown as such, warning given). To check by Robert: a
  connection to the EDB server with the new build.

**Released: pgTestBuilder 1.1.0** (frozen 2026-11-18, `releases/pgTestBuilder/1.1.0/`, see `RELEASE-1.1.0.md`).
Packages built 2026-11-18 and in `releases/pgTestBuilder/1.1.0/` with checksums (the Linux package has no macOS
file attributes anymore: checked); packages, source archive and docs match. All points checked by Robert (fallback method on fb_test.phone bigint, first-run line, packages). Changes after the freeze go into
1.2.0.

**Released: pgTestBuilder 1.2.0** (frozen 2026-11-19, `releases/pgTestBuilder/1.2.0/`, see `RELEASE-1.2.0.md`).
Packages built by Robert 2026-11-19 and in `releases/pgTestBuilder/1.2.0/`, SHA256SUMS over all 5 files
(checked). The Linux program says "pgTestBuilder 1.2.0" (`pgTestBuilder version`, checked in the
sandbox). Detect timeout checked by Robert 2026-11-19 (ptb_slow_test locked from a second session: skipped
after 60 s with the message, the other tables sampled). Windows package checked by Robert 2026-11-19 in a Windows 11 VM: the window opens and the title is
"pgTestBuilder 1.2.0". **1.2.0 is complete.** Changes
after the freeze go into 1.2.1 or 1.3.0. Contents of 1.2.0:
- **Shared data folder** (built 2026-11-18, tested by Robert on the Mac: stick folder, /Users/Shared/pgTestBuilder with first-run lines, warning in two windows; on Linux: sudo ./install.sh, /var/lib/pgTestBuilder with group users; on Windows: files stored in C:\ProgramData\pgTestBuilder): profiles/, policies/, locales/ and
  audit/ in one folder per computer for every user: macOS /Users/Shared/pgTestBuilder, Windows
  C:\ProgramData\pgTestBuilder, Linux /var/lib/pgTestBuilder (install.sh with sudo creates it).
  Write access for the users is the customer's responsibility (the program asks 775/664 and never
  changes rights). Fallback ~/pgTestBuilder with a warning; a start folder that already has
  profiles/ or policies/ is used (stick, development). "Data folder" button opens it (no switching);
  Log "Data folder: … (why); OS user …"; warning before overwriting a profile someone else saved;
  "Run by: <OS user>" in the audit report ({{os_user}}) and in the Build and command-line logs.
  Linux: `sudo ./install.sh` makes the installing user owner and his primary group the group of
  /var/lib/pgTestBuilder (2775, setgid, default ACL when setfacl exists) and of its files in
  /usr/local; in the shared folder the program uses umask 002 for itself (tested in the sandbox:
  a second group member can edit files made with login umask 022). install.sh warns when an
  existing data folder has another group than the installation (with the chgrp/chmod commands).
- **PostgreSQL 15 and newer** (built 2026-11-18; PostgreSQL 17 accepted by Robert: the krdba run on 17 worked up to the conperiod error, which is fixed; the fixed foreign-key query is the same one that runs on 16 in the sandbox): minimum was 18, now 15 (the
  masking functions need regexp_substr, 15+); the foreign-key query adapts to the server (no NOT
  ENFORCED and no temporal FKs before 18; fixed 2026-11-18 after Robert's test on 17: temporal
  FKs are 18, not 17); the target must run the same or a newer
  major version than the source. In the sandbox all 28 catalog/structure queries and the masking
  functions run on PostgreSQL 16. To check by Robert: a Build with a 16 (and 15/17) source.
- **Schema list without empty schemas** (built 2026-11-18, tested by Robert: schemas with zero tables are hidden): the Choose... list
  hides schemas without tables unless "Show schemas without tables" is ticked (ticked ones stay
  visible; "N schemas without tables are not shown"); the "schema does not exist" message lists
  only schemas with tables (and the number without). Found on an EDB server (dbms_aq, aq$_agent, ...).
- **Version in the Linux and Windows packages** (built 2026-11-18; checked 2026-11-19: Linux "pgTestBuilder 1.2.0", Windows window title "pgTestBuilder 1.2.0"): package.sh
  writes the version into the copied version.go before fyne-cross runs (as in pgdemo); fyne-cross
  ignored -ldflags. Checked: the released 1.1.0 Linux program says "pgTestBuilder 1.1.0 (dev
  build)" (Windows built the same way; macOS is right). 1.1.0 stays frozen: known point.
- **Set the class of many tables at once** (built 2026-11-18, tested by Robert on nibsechis: 5 his_ tables to Ignore in one go): the Tables tab
  filter takes a pattern (`his_%` / `his_*`: % and * = any text, _ ordinary), and "Set class for
  shown tables..." sets the class (and % for Driving) of every table in the list after a
  confirmation; the Log says how many changed.
- **Detect: skip ignored and empty tables, survive slow tables** (built 2026-11-18, tested by
  Robert 2026-11-19: ignored tables skipped on nibsechis, a locked table skipped after the 60 s
  timeout with the message, the other tables sampled; after Robert's statement timeout on his_pab_partij_bijlage): ignored tables and tables
  with 0 rows (statistics) are not sampled (earlier results kept); text values are read up to
  4,000 characters; every table in a savepoint, so a table that fails (60 s timeout) is skipped
  with a warning and a message instead of stopping Detect. A table set from Ignore to another
  class after Detect: the Log says to run Detect again. Tested in the sandbox: pattern filter,
  sample query, savepoint after a timeout (PostgreSQL 16).
- **Relationship suggestions skip ignored tables** (built 2026-11-18, tested by Robert on nibsechis: only the 2 suggestions for copied tables shown; after
  Robert's test run on nibsechis, where 8 suggestions for the ignored his_ tables had to be
  rejected one by one): suggestions whose child or parent table has class Ignore are left out of
  the Suggestions window and the count on the button, with a line "N suggestion(s) with an
  ignored table are not shown". They are not rejected: they come back when the table gets
  another class.

## Done and tested

- **EDB Postgres Advanced Server as source** (closed 2026-11-19 by Robert): production and its
  DEV/test databases are almost always the same distribution, and choosing a matching target is
  the DBA's responsibility. The visible problem (EDB's many package schemas without tables in the
  schema list) is solved by hiding schemas without tables (1.2.0); since 1.2.1 the checks name
  the server product and warn for forks.

- **Update rules after Detect** (2026-11-18, pgTestBuilder 1.1.0): after a Detect run the
  changed suggestions are listed with "Update N rules" (as for a policy change); rules chosen
  differently are left alone, a rule that already is the new suggestion is not listed. Tested
  by Robert.

- **Faster JSON masking** (2026-11-18, pgTestBuilder 1.1.0): the method of each JSON key is
  looked up once per Build and remembered, instead of testing every key of every document
  against the name patterns (about 30 µs per key). Same masked result (byte-identical in the
  sandbox). Large Build nibsec → ni_nibsec, same profile and seed: `customer_contacts`
  (849,729 rows, 6 masked columns) 3m44.7s → 1m36.7s (3,780 → 8,790 rows/s), data copy
  7m29s → 5m23s, Build 11m55s → 9m50s, tested by Robert.

- **Command line** (2026-11-16): `pgTestBuilder run --profile <file> --target <schemas>` on the
  Mac against 192.168.178.140, nibsec_cron → nibsec_cron_tst, exit code 0, password from
  .pgpass, audit report and run log written.
- **Company names** (2026-11-17): `company_name` / `fake_company`, tested by Robert.
- **Policy change warning** (2026-11-17): the list of changes and "Update N rules" on loading a
  profile, tested by Robert.
- **Logo in the audit report** (2026-11-17): `audit/logo.png` is in place and shows in the PDF.
  A missing or unreadable image is left out of the PDF and named in the log (tested in the
  sandbox).

- **Audit report in the house style** (2026-11-17, pgTestBuilder 1.0.1): colours in the PDF via
  the `pdf-style` line in `audit/template.md` (navy bands, amber accents, striped tables, "At a
  glance" section), tested by Robert. Old template: `audit/template_before_style.md`.

- **Release pgTestBuilder 1.0.1** (2026-11-17): sources, packages and checksums in
  `releases/pgTestBuilder/1.0.1/`; the 1.0.1 packages contain the logo and template (`audit_default`).

- **Logo and template in the packages** (2026-11-17, pgTestBuilder 1.0.1): on a new computer
  the first report copied them from the package and the PDF showed the logo, tested by Robert.

## Decided not to build

- Following the rows below selected rows: good driving-table settings cover it (user knowledge).
- Reusing the source password for the target: entering it twice is a useful reminder that
  it is the same server.
- Refreshing an existing test schema (only masked data, or only new rows), decided
  2026-11-18: a refresh is a regular full Build of the schema.
- Mesa's opengl32.dll in the Windows package, decided 2026-11-19: FIRST_START.txt explains it;
  installing it when needed (VM, Remote Desktop) is the system administrator's responsibility.
- Checking that source and target are the same product (e.g. EDB to community PostgreSQL, with
  EDB's own types such as varchar2, number, date), decided 2026-11-19: choosing a matching
  target is the DBA's responsibility. pgTestBuilder only names the product and warns for forks.
