# Releases

Released versions are kept in `releases/pgTestBuilder/<version>/` (packages and `SHA256SUMS`).
This site is published per release; pick a version with the switcher at the top of the page.

## What is new per version

- **1.5.1**: JSON allowlist and paths checked against the paths *Detect* saw; JSON
  values in full in the Masking preview; definitions changed by pgTestBuilder listed in the audit
  report; ⚠ when the data folder is open to other users, with the commands for folders made
  before 1.5.0 ([Profiles](usage/profiles.md)); no file name starting with `-`; Enter-Enter past
  the superuser window; the release check says when Detect must run again (and the command line
  what to do); ⚠ / ✗ on check lines in the Log and the run log; no Dutch license plate seen in
  names like "Nova 12"; the Policy line refreshed on Save; a tidier JSON method window; and the
  fixes from the tests of 1.5.0 (JSON window modes, *Set method...* confirmation, strict mode
  counting, "N marked not sensitive" in the summary).

- **1.5.0**: the answers to the code review of December 2026: source and target identified by
  cluster and database (also inside the Build), production databases refused, objects in other
  schemas only dropped with a reason, one lock per target schema; one release check for the
  window and the command line (*Fix first* or build with a reason); random samples, strict privacy
  mode and full replacement of free text and JSON (allowlist); no data values in logs and reports,
  diagnostic logging, group-only files and safe file names; SSL *verify-full* by default and a
  superuser warning with an example login script; copied definitions rewritten with an SQL lexer
  and listed for review; a shorter checks window.
- **1.4.3**: unique-safe masking on UNIQUE columns (equal fake names, companies and logins
  numbered, Type4Type one-to-one), the option *Add a counter (every value unique)* per column
  (also in *Set method...*), and the method *Fake username* with login detection ([Masking design §4](design/masking-design.md#4-methods)).
- **1.4.2**: the table class *Structure only* (created empty, foreign keys to it NOT VALID), the
  reachability check on the Tables tab ("⚠ not reached from a driving table"), *Set method...*,
  *Reset to suggestions...* and *No masking...* for the shown columns on the Masking tab (with a
  tidier layout), the *Structure SQL* window usable on very large schemas, no virtual FK
  suggestion of a column to itself, and the Ginkgo tests (138 specs, see [Testing](developer/testing.md)).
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

Open work is kept in `TODO.md` in the repository.
