# TODO – pgTestBuilder

Status of 2026-12-21 (after 1.5.1). pgdemo has its own TODO (`pgdemo/TODO.md` on the stick).

## Open

1. **Certificates for the command line** (future; now part of item 14, SEC-005)
   Log in with a client certificate instead of a password (sslmode, sslcert, sslkey,
   sslrootcert in the profile: only paths, no secrets).

2. **Recurring ~100 ms delays** (found 2026-11-25 in Robert's log analysis, to investigate)
   Almost every kind of statement has an average of 10-13 ms but a maximum of 94-104 ms (SELECT,
   INSERT, CREATE INDEX, ALTER TABLE, ANALYZE, CREATE FUNCTION). Such a uniform maximum suggests
   a delay outside the statements: network or server, e.g. TCP delayed acknowledgement (~100 ms
   with small packets). To check: many small statements with psql and \timing against
   192.168.178.140 (same spikes or not); count the ~100 ms statements in a detailed log; another
   server or a local connection for comparison. pgTestBuilder may not be the cause.

3. **"Missing parent: set NULL" for real foreign keys** (idea 2026-11-26, to design)
   Now every parent that a selected row points to is copied, because the foreign key is created
   in the target (e.g. Nibble: 96 parent companies via customers.parent_customer_id; Nibble mini:
   753 owners of addresses that selected rows point to). Idea: an option per real foreign key,
   "missing parent: copy it (default) / set the column to NULL", as virtual FKs already have
   ("orphans: set NULL"). Then the parent is not copied and the reference is emptied in the copy.
   Only for columns that may be NULL (not for NOT NULL columns or primary key parts); changes the
   data (a subsidiary loses its parent), so it shows in the Preview and the audit report.
   To decide: where to set it (Relationships tab per foreign key), multi-column keys (all
   columns NULL), and the interplay with masking of the same column.

4. **Measure the temporary indexes at 1%** (from the 1.4.1 test)
   nibsec_10m, customers 1% driving, seed 22344566: Calculate without indexes, then with the 3
   proposed (sales_orders, purchase_order_lines, tickets); compare the "Down, round ..." steps
   and the index build time in the log analyser. Also check that the second window shows the
   exact share and "last Calculate: X s in these steps".

5. **Tests with Ginkgo** (approved by Robert 2026-12-02, as in pgdemo and QNibbler; phase 1 built 2026-12-02 and
   tested by Robert with the real Ginkgo (`ginkgo -r -v`): 2 suites passed)
   Ginkgo v2.35.0 and Gomega v1.44.0 (Robert adds them with `go get`), a suite in package main
   (`pgTestBuilder_suite_test.go`) and one for `internal/nibbler`; `go test ./...` or
   `ginkgo -r -v`. Checked in the sandbox against a stand-in with the same API. Lessons from
   pgdemo: no HaveKey / ContainElement on a large collection in a loop; no package-level name that
   Ginkgo or Gomega also exports (checked: none of the 137 exported names of package main clashes).
   - Phase 1, no database (all at once, Robert's choice): classify (class suggestion), vfk
     (suggestions incl. no column to itself, validation), srcidx (2% rule, shares, index names),
     mask (methods deterministic, Type4Type, BSN, IBAN, key-safe), policy (suggested rule, Reset),
     profile (save/load, unknown class), logan (analyser on a sample log), nibbler.
     Built: 10 files, 119 specs (115 in package main, 4 in internal/nibbler); all pass in the
     sandbox against the stand-in, and three bugs put in on purpose (the self-column suggestion,
     the 2% boundary, Parent only in the down steps) were each caught. For testability the
     decision part of Reset / No masking moved into planMaskReset and planNoMasking
     (`ui_maskbulk.go`, no change in behaviour). README section "Tests".
   - Phase 2, with a database (right after phase 1): selection and Build against a real
     PostgreSQL, skipped when no test database is set.
     Now needed for item 19 (BUG-001): in CI against PostgreSQL 15–18; skip or fail only
     remains a question for go test locally.

6. **Masking tab: is "No masking..." still needed?** (Robert 2026-12-11, to decide after some runs)
   Next to Set method (1.4.2). Keep / Not sensitive are documented decisions (audit: "Kept by the
   DBA" with reason, "Marked not sensitive"); no rule is a gap (⚠ NOT masked, release check).
   Options: (A) remove the button; (B) remove it, "— No rule (remove) —" as first item of Set
   method. Also: Keep via Set method has no reason (empty in the audit); ask for one?


7. **User report: a new driving table got 100%** (2026-12-15, waiting for the user's click path
   with 1.4.3)
   Checked in the code: no path gives a new driving table 100%; the default is 10%
   (row: class to Driving without a percentage; Set class for shown tables: the field starts at
   10; profile: invalid → 10; saving: only driving tables keep a percentage). Possible causes:
   (1) the same table was Driving 100% earlier in the session, then another class, then Driving
   again: the old percentage comes back (fix if so: always start at 10%); (2) 100 typed in the %
   field of Set class for shown tables; (3) the Preview shows 100% selected while the setting is
   10% (rows needed as parents are always added, "+ N required"). Asked for: where the 100%
   showed, the class before Driving, the detailed log (every class change is logged).

8. **Documentation site** (Robert 2026-12-15, as in pgvillage; built 2026-12-15, on the stick; docs only,
   no new version: published at the next release)
   mkdocs-material: `mkdocs.yml`, `docs/`, `docs-requirements.txt`, set up like pgvillage
   (pgvillage's files in `_ref/` on the stick): theme, features, markdown extensions and the mike
   version switcher as pgvillage; plugins search, social, tags, privacy (not kroki, gen-files,
   literate-nav, redirects: pgvillage's own); an explicit nav; logo/favicon from Icon.png.
   Content moved from README, DESIGN and MASKING into docs/: index, installation, usage (gui,
   cli, profiles, masking), design (overview, masking design), developer (building, testing),
   releases. README short with a link to the site; TODO.md stays out of the site.
   CI: a new `.github/workflows/ci-run-on-pr.yaml` on pgvillage's pattern: test (go vet, go test /
   Ginkgo, with Fyne's system packages), docs (`mkdocs build --strict`), `CI result` needing both.
   Publishing: `.github/workflows/build-and-publish-docs.yaml` as pgvillage's, with mike to
   gh-pages on every release (short tag 1.4.x, alias latest), installing from
   docs-requirements.txt, mike set-default latest in the workflow, a version input for manual
   runs. For Robert / an org admin: enable GitHub Pages (source: the gh-pages branch).
   Checked here with the mkdocs on Robert's machine (1.1.2, no Material, no mike): content, links
   and nav with --strict; the Material theme and mike only run in CI.
   Built: docs/ (12 pages, incl. design/performance.md from README "Performance"), mkdocs.yml,
   docs-requirements.txt, .github/workflows/ci-run-on-pr.yaml + build-and-publish-docs.yaml,
   README short. build/package.sh puts README, docs/design/masking-design.md (as MASKING.md) and
   docs/usage/cli.md (as COMMAND_LINE.md) in the packages. Go comments point to docs/.
   Done by Robert 2026-12-16: `git rm DESIGN.md MASKING.md` (content in docs/design/), site_url
   and repo_url in mkdocs.yml checked (github.com/pgvillage/pgTestBuilder). Still open: GitHub
   Pages on the gh-pages branch (org admin); `CI result` as the required check (github-settings).
   First real check: the docs job in CI.

9. **User manual in the program** (Robert 2026-12-16; built 2026-12-16, on the stick, for the next
   release). Help › *User manual*, *Masking*, *Command line*, *Documentation site (latest
   version)*, then About. The docs/ pages and the nav of mkdocs.yml are embedded (go:embed,
   manual.go): a click writes them as HTML pages to the user's cache folder
   (pgTestBuilder/manual-<version>) and opens the page in the browser, so no "not found" from a
   package, the stick or go run (Robert's choice over shipping the pages as QNibbler does).
   internal/mdhtml: QNibbler's converter, extended (nested lists, note boxes, images, .md links
   to .html, heading ids as MkDocs, the site nav, a link check). go test checks docs/: every page
   in the nav, no broken link or heading. 175 specs (147 + 24 mdhtml + 4 nibbler).
   Tested by Robert 2026-12-16: "it all looks good" (Help items, pages, links). Fixed after his
   test: the current page under a group (Usage, Design, ...) is highlighted in the menu.
   Later (QNibbler): use this mdhtml there too ("QNibbler maybe needs a rewrite").

## After the freeze of 1.5.0 (frozen 2026-12-18 on Robert's request)

Frozen before all tests were done (listed in RELEASE-1.5.0.md); a problem found becomes 1.5.1.
Still to do:
- Robert tests: the audit report of a Build (rows Logins, Source/Target connection, Profile
  saved, Diagnostic logging; section Definitions to review); group 2 tests 4-8 (JSON method
  window with allowlist, partially masked status, Set method "Only columns without a rule",
  strict mode "strict_privacy": true, CLI exit 2 / 3); groups 3/4 (Keep refused in the window,
  Structure SQL on nibsec, diagnostic logging and the question at closing, CLI --log diagnostic,
  an odd target schema name); SSL verify-full (needs a server certificate; else check the ⚠);
  the checks window growing with Show all.
- PostgreSQL 15 (test 9): Robert's tester, with a package built as 1.4.90.
- Done at the freeze (Claude): build/VERSION 1.5.0, releases/pgTestBuilder/1.5.0/ with
  RELEASE-1.5.0.md, the source archive and SHA256SUMS; docs/releases.md; AUDIT-2026-12.md
  statuses. Robert 2026-12-18: the three packages built, SHA256SUMS of all five files checked
  OK; git done (Robert, 2026-12-18).
- CI matrix PostgreSQL 15-18 (item 5 phase 2), promised to the auditor for BUG-001.
- Tested by Robert after the freeze (2026-12-18, installed 1.5.0): the audit report rows Logins,
  Source/Target connection, Profile saved, Diagnostic logging and the section Definitions to
  review (0 for nibsec) - OK. Changed after the freeze (for 1.5.1): a full stop after
  {{release_check}} in audit/template.md and template_example.md.
- Found by Robert in 1.5.0 (2026-12-18), fixed for 1.5.1: the JSON method window carried the
  text of one mode to another; switching from Paths to Allowlist with "$.contact.email =
  fake_email" lines and Set would have KEPT those paths unmasked (the allowlist read the path of
  "path = method"). Now each mode keeps its own text, an allowlist line with "=" is refused
  (red line), the box shows 4 lines (ui_masking.go, release_test.go). Advice until 1.5.1: in
  1.5.0 empty the box before Set when switching to Allowlist.
- Found by Robert in 1.5.0 (2026-12-18), fixed for 1.5.1: Set method for shown columns did
  nothing after Next...: the new window (red-line fix) opened the confirmation and then closed
  itself, and closing a Fyne window also closes the windows opened on top of it. Now the
  confirmation opens after the window has closed (ui_maskbulk.go). Tested by Robert (dev build):
  the confirmation appears, 2 columns set, release check passed.
- For 1.5.1, next coding session (Robert 2026-12-21): the superuser window gives *Continue as
  superuser* the focus, so Enter confirms and a login with a superuser goes Enter-Enter (login
  form, then this window). BUILT 2026-12-21 (round 2); tested by Robert 2026-12-21: Enter-Enter works. OK.
- For 1.5.1, next coding session (Robert's test 2026-12-21): after Save the Policy line of the
  Masking tab still says "the policy changed since the rules were saved (old -> new)" until the
  profile is loaded again; the release check itself is right (the policy problem is gone).
  Refresh the Policy line on Save. BUILT 2026-12-21 (round 2); tested by Robert (/Users/Shared profile): remark gone at Save, release check 208 -> 207. OK.
- For 1.5.1, next coding session (Robert's test 2026-12-21): in strict mode, a Detect from before
  1.5.0 (no columns recorded) shows in the release-check summary as "1 column(s) added or changed
  since the last Detect"; it should say "Detect must run again (the last one did not record the
  columns)". The detail line is right (release.go Summary). The command line's advice after it
  ("Decide about them in the window: a method, Keep with a reason, or Not sensitive") should then
  say "run Detect in the window and save the profile" (cli.go). BUILT 2026-12-21 (round 2, to test).
- For 1.5.1, next coding session (Robert's test 2026-12-21, command line): the run log shows the
  check lines without a mark ("Source check: Source login "postgres" is a superuser"); give
  warnings and errors the same ⚠ / ✗ as the window (cli.go). BUILT 2026-12-21 (round 2); ⚠ seen in the window Log by Robert (run log: to see).
- For 1.5.1, next coding session (Robert's test 2026-12-21): the Diagnostic logging confirmation
  has fixed line breaks inside its sentences, which the window wraps again ("the full SQL of /
  copied functions"); use one wrapped text without them (ui_dlog.go). BUILT 2026-12-21 (round 2); tested by Robert: one even paragraph. OK.
- Tested by Robert 2026-12-21 (dev build, stick): diagnostic logging - confirmation, first line
  "# DIAGNOSTIC: ...", the closing question (path, warning, delete by default), Close and delete
  removes the file, the log analyser reads it - OK. The 0600 rights cannot be checked on the stick
  (exFAT shows the same rights for every file): check in /Users/Shared with the installed version.
  Also OK: Cmd-Q shows the closing question. A diagnostic file stays only when the program is
  stopped without closing (the Terminal session it was started from ended; a crash): by design,
  as documented for the detailed log.
- For 1.5.1 (Robert 2026-12-18): the Masking summary counts "Not sensitive" separately: "37 with a
  rule · 2 marked not sensitive" (it was left out of "with a rule" without a word; ui_masking.go).
- Found by Robert in 1.5.0 (2026-12-21), fixed for 1.5.1: in strict mode a sensitive-looking
  column without a rule was counted twice (unmasked and undecided). Now one column, one problem
  (release.go, spec in release_test.go).
- Tested by Robert 2026-12-21 (dev build, stick, "strict_privacy": true): strict mode end to end -
  206 undecided columns set Not sensitive in one go, policy change gone after Save, a Detect from
  before 1.5.0 asked again, the new random sample found "possibly license_plate" in projects.name
  (DBA kept Not sensitive), release check (strict): passed. OK.
- Tested by Robert 2026-12-21 (dev build, command line, strict mode, --log diagnostic): exit 2 with
  the saved profile's old Detect (nothing written), after Save exit 0 with "Release check: passed
  (strict privacy mode)", Profile last saved line, diagnostic log in audit/, the lexer's
  'nibsec'::regnamespace rewrite in view fk_graph (Build warning). OK.
- For 1.5.1, next coding session (Robert's test 2026-12-21): false positive - Detect marked
  nibsec projects.name ("Mercury 2", "Aurora 3", "Falcon 1", ...) as "possibly license_plate"
  (10 of the sample). Likely the German plate pattern (rePlateDE, detect.go: 1-3 letters, space,
  1-2 letters, 1-4 digits) matching short project names; check which values matched, and tighten
  the foreign plate detectors (e.g. only for locales the policy uses, or the hyphen form only).
  BUILT 2026-12-21 (round 2; the cause was the Dutch detector); tested by Robert: Detect says
  "projects.name: no longer sensitive-looking (was license_plate)", 40 -> 39 sensitive-looking. OK.
- Build round 2026-12-21 (1.5.1, six items, specs in r151_test.go, 236 specs pass, vet linux /
  windows / darwin OK): leading "-" in file names; JSON paths seen by Detect stored in the profile
  (json_seen) and checked on Set in the JSON window (allowlist and paths; red line, Set again =
  keep anyway, logged); Masking preview shows JSON in full (before/after, lines of 100) in a
  label that opens at the left; audit "Changed by pgTestBuilder (n)" in the definitions section
  (.md/.pdf/.txt, json field definition_changes); ⚠ data folder open to others (Log at start,
  source checks, CLI run log) with the chmod command; upgrade note in docs/usage/profiles.md;
  1.5.1 entry in docs/releases.md (in progress). Still to put in RELEASE-1.5.1.md at the freeze.
- Build round 2 2026-12-21 (1.5.1, ten items; 238 specs pass; vet linux / windows / darwin OK):
  superuser window Continue has the focus and takes Return/Enter (enterButton, ui_form.go);
  Diagnostic confirmation without fixed line breaks; Policy line refreshed on Save
  (updatePolicyLine, called by updateSummary); release check kind "Detect must run again" for a
  Detect from before 1.5.0, CLI advice from ReleaseCheck.Advice ("Run Detect in the window ...");
  ⚠ / ✗ on check lines in the Log and the CLI run log (Check.Mark); license plate false positive
  was the DUTCH detector (isLicensePlateNL dropped the space: "Nova 12" -> NOVA12 = XXXX99), now
  with separators only three groups of letters or digits count; JSON method window: JSON right
  after "none", list 200 high, dialog 900; preview lines break after a space; data folder warning
  "other users of this computer (outside the group)", command on a line of its own.
- Tested by Robert 2026-12-21 (dev build, build round 1.5.1): JSON window $.contact.country ->
  red line "Not in the documents Detect sampled", $.language accepted at once; Masking preview
  JSON in full, opens at the left; audit "Changed by pgTestBuilder (1)" in .md/.txt/.json; data
  folder ⚠ in the Log and the source checks (pgTestBuilder, profiles, policies, locales 0755,
  audit 0775; logs 0770 left out); after the chmod all folders 0770. OK; after a restart no data folder ⚠ in the Log or the checks. OK.
- For 1.5.1 polish (BUILT 2026-12-21, round 2; (a) tested by Robert: lines break after ", ", OK): (a) JSON preview breaks lines mid-word ("ne/wsletter"):
  break after ", " or a space near 100; (b) data folder warning wording "users outside the group
  of this computer" -> "other users of this computer (outside the group)"; (c) that Log line is
  too long to read (runs off the screen): wrap it or put the command on its own line.
- Noted (design, no change unless Robert asks): the JSON allowlist keeps booleans and null
  (only strings and numbers are replaced), as the window says.
- Found while testing: the old test report "-Test-_20261221_091535.*" in audit/ broke a plain
  "ls -t *.md" (read as an option): the reason for the 1.5.1 fix. Robert removes it by hand.
- Tested by Robert 2026-12-21 (dev build): the JSON method window - each mode keeps its own
  text, an allowlist line with "= method" refused (red line), contact.country saved as
  $.contact.country, status "JSON (allowlist: 1 kept)", the text box visible again. OK.
- Tested by Robert 2026-12-21 (dev build, Build to ni_nibsec): JSON allowlist end to end.
  Allowlist $.language: language kept (nl/en/de), contact.email and contact.phone filler text.
  (First try with $.contact.country gave NULL: that key is not in the pgdemo data.) OK.
- Tested by Robert 2026-12-21 (dev build): odd target schema "../Test Ä". Schema created with
  exactly that name; audit report written inside audit/ as -Test-_20261221_091535.*, report
  shows "schema ../Test Ä". OK.
- For 1.5.1: safeFileName should not let a name start with "-" (a file "-Test-_..." is read as
  an option by ls/rm in a shell). Replace a leading "-" like a leading dot. BUILT 2026-12-21
  ("../Test Ä" now gives _Test-_...; to test).
- Tested by Robert 2026-12-21 (dev build): Structure SQL window. Summary line, the warning
  "view fk_graph: the schema reference 'nibsec'::regnamespace now points to the target schema",
  SQL with BEGIN / search_path / DROP + CREATE SCHEMA. OK.
- Approved by Robert 2026-12-21 for 1.5.1, BUILT 2026-12-21 (on the stick, to test): the audit report says "Definitions to review (0)" and
  does not mention that the tool changed view fk_graph ('nibsec'::regnamespace -> target). That
  warning (ddl.go, p.Warnings) is not in the report. Add a line per automatic rewrite to the
  report, e.g. under the review section: "Changed by pgTestBuilder (1): view fk_graph ...".
- Tested by Robert 2026-12-21 (macOS, shared folder /Users/Shared/pgTestBuilder): file rights.
  logs/ drwxrwx--- (0770, made by 1.5.0); diagnostic log -rw------- (0600); detailed log
  -rw-rw---- (0660). OK.
- Found 2026-12-21: folders made before 1.5.0 keep their old rights (audit 0775, locales,
  policies, profiles 0755: readable by other users of the computer). By design 1.5.0 never
  changes existing rights, but RELEASE-1.5.0.md only mentions files, and gives no command.
- Approved by Robert 2026-12-21 for 1.5.1, BUILT 2026-12-21 (on the stick, to test): upgrade note with the commands
  (chmod 770 audit locales policies profiles; chmod 660 on the files in them), and a ⚠ check
  at start when the data folder or a subfolder is open to others (like openToOthers for a
  profile file).
- Approved by Robert 2026-12-21 for 1.5.1, BUILT 2026-12-21 (on the stick, to test): warn when an allowlist path does not occur in the
  documents Detect sampled ("$.contact.country not found in the sample").
- Approved by Robert 2026-12-21 for 1.5.1, BUILT 2026-12-21 (on the stick, to test): Masking preview shows JSON values in full, wrapped,
  starting at the left edge (now cut off after about 40 characters, box scrolled right).
- For 1.5.1, next coding session: in the JSON method window the method list above the divider
  is now so small that the JSON option is half cut off; give it a little more room
  (ui_masking.go, split offset / list height). BUILT 2026-12-21 (round 2); tested by Robert: JSON right after "none", whole list visible. OK.
- Strict mode decision (Robert 2026-12-18): every column needs an explicit choice, key columns
  too (no exemption for keys that do not look sensitive). Clearing them in one go: Set method...
  "Not sensitive" with "Only columns without a rule". Tested: 208 problems = 1 policy change +
  4 partial without a reason + 203 undecided columns.

## Code review findings (2026-12-18)

Group 2 built 2026-12-18 (items 10, 15, 16). Changed: release.go (new), release_test.go (new),
audit.go, cli.go, detect.go, mask.go, pg.go, policy.go, profile.go, ui.go, ui_build.go,
ui_maskbulk.go, ui_masking.go; docs design/masking-design.md, developer/testing.md, usage/cli.md,
usage/gui.md, usage/masking.md. Tests to do by Robert: release check in the Masking summary; Keep
without a reason; Build with problems (Fix first / override reason, audit "Release check" line);
JSON method modes and allowlist; "partially masked" status; Set method "Only columns without a
rule"; strict mode via "strict_privacy": true; CLI exit 2 / 3.
Fix during Robert's test (2026-12-18): the policy change window missed a JSON rule moving from
"all strings" to the allowlist (compared method names only; now ruleKey, policydiff.go,
policydiff_test.go, 221 specs); the status said "partially masked" twice (ui_masking.go).
Also from Robert's test: the Build confirmation's red line and schema field stayed out of view
(now fixed below the scrolling part); the release-check box of the audit template shows
{{release_check}} (audit/template.md, old one in template_before_release.md).

Groups 3 and 4 built 2026-12-18 in one "big build" (Robert), with the small fixes from the group 2
test (Keep refused with a red line inside the method windows, a "Reason" label, JSON option text
"allowlist: none (every value replaced)"). Items 13 (light measures), 14, 17, 18, 21, 22: built, to
test by Robert. 252 specs, vet OK (linux, windows, darwin); the lexer rewriting also checked in the
sandbox PostgreSQL 16 (function, trigger and view rebuilt: the trigger writes into the target,
the literal logic unchanged, dynamic SQL listed). New files: safefile.go, logfilter.go, connsec.go,
sqllex.go, ui_form.go, fileperm_unix.go, fileperm_windows.go and their specs. Deviations from the
design, confirmed by Robert 2026-12-18:
- the Diagnostic tick box is in the Log tab (next to the detailed log's file), not under
  "Detailed log to file" in the bottom bar (no room there);
- the Build confirmation does not list the leftovers itself (the structure is read only during
  the Build): for a target in the source database it says where they are (Log, audit report,
  Structure SQL before the Build).
Tests to do by Robert: see the list in the chat of 2026-12-18 (group 3/4).

23. **Superuser logins** (Robert 2026-12-18, design agreed; built 2026-12-18, to test by Robert,
    release 1.5.0): a superuser source or target login gives a ⚠ in the checks and a window after
    connecting: Continue as superuser (recorded: Log, audit row "Logins"), Show example script,
    Cancel. The script (superuser.go) creates one login pgtestbuilder with only the rights needed
    (CONNECT, TEMP, USAGE, SELECT on the source; CREATE, TEMP and ownership of the target schemas;
    optional EXECUTE on pg_control_system()); the same role on a separate target server, as the
    copied objects get the source login as owner (no role membership: the same on 15 and 16+).
    Checked in the sandbox PostgreSQL 16: no superuser, reads the source, rebuilds the owned
    target, cannot change the source. CLI: the ⚠ line and the audit row, no stop. 257 specs.
    With it (Robert 2026-12-18, tested): the checks window shows warnings and errors first and
    folds the passed checks into one line (Show all); no window when every check passed; the SSL
    and superuser check lines made short (ui_checks.go). 258 specs.

Build order agreed 2026-12-18: (1) safety of the target: items 12, 11, 20, 19; (2) the shared
release check, item 10, with 15 and 16 on top; (3) logging and file names, items 17 and 18;
(4) SSL, item 14, item 21 and the cleanup, item 22.

**Group 1 built 2026-12-18** (items 11, 12, 19, 20): new targetguard.go (identity, environment
label, objects in other schemas, targets.json, BuildGuard checked inside the Build transaction);
checks.go, pg.go (checkTarget, BuildWithData, BuildTarget), build.go (lock per schema,
lock_timeout, guard before the DROP), cli.go / cli_pg.go (--drop-dependents, exit code 5),
ui_build.go (confirmation with the objects and a reason), ui_login.go, ui.go, ui_masking.go,
audit.go (source/target identity, objects dropped: {{source_identity}}, {{target_identity}},
{{external_dropped}}), ddl.go (Structure SQL comment). Docs: usage gui, cli, profiles
(targets.json), design overview, masking design §8, testing. 194 specs (166 + 24 + 4), the
19 new ones in targetguard_test.go. The SQL tested on PostgreSQL 16 in the sandbox: the
dependency query gives exactly the external part of DROP SCHEMA ... CASCADE's own list (views,
view chains, FKs, defaults, column of an enum type, functions, triggers, policies, partitions;
objects between target schemas not counted); serverInfo with and without the right to
pg_control_system() (no failed transaction); the locks with two sessions (overlap stops, separate
sets and another database do not); lock_timeout. Version review: no other SQL needs 16 or newer
(regexp_substr needs 15).
To test by Robert: target check (identity lines, a view in another schema on the target), Build
with that view (list, reason required, audit report), a second Build into an overlapping set, the
production label, targets.json, the command line (exit code 5, --drop-dependents), and a target on
PostgreSQL 15.

Group 1 tested by Robert 2026-12-18 on 10.0.200.110 (PostgreSQL 18.7, his new office server;
source nibble.nibsec made with pgdemo, target ni_nibsec in the same database):
- passed: ginkgo -r -v 194 specs; identity lines (cluster 7716563381566598667, nibble oid 17514)
  for source and target, "same database, different schema"; view public.demovw1 listed in the
  target check and the Build confirmation, empty reason refused ("nothing was done"), Build with
  a reason, Log line "accepted by robert: <reason>"; a view made after the confirmation
  (demovw3) stopped the Build inside the transaction ("since the confirmation, 1 more ...
  Nothing was changed. Click Build again"); two `run`s at the same second: one built, the other
  stopped "another Build into schema ni_nibsec is running; nothing was changed", exit code 1.
- passed (test 5): a psql session holding ACCESS SHARE on ni_nibsec.customers: the Build waited
  30 s at DROP SCHEMA and stopped "another session is using schema ni_nibsec (waited 30s); close
  it and try again; nothing was changed", target unchanged.
- passed (test 6): ALTER DATABASE nibble SET pgtestbuilder.environment = 'production': target
  check shows "..., environment production" and refuses the target (✗). Label reset afterwards;
  a normal Build ran fine. Also passed: the label set after an approved target check: the Build
  stopped inside the transaction ("the target database is labelled production ... nothing was
  changed").
- passed (test 7, first half): targets.json with {"allowed": ["otherhost:5432/x/y"]}: target check
  ✗ "Not a registered test target (/Volumes/ClaudeData/pgTestBuilder/targets.json):
  10.0.200.110:5432/nibble/ni_nibsec".
- test 7 second half: targets.json changed to {"allowed": ["10.0.200.110:5432/nibble/ni_*"]};
  afterwards renamed to targets.json.example (no registry active; the example stays for admins).
- Decision Robert 2026-12-18 on targets.json: kept for now as an optional guard rail that the DBA
  group switches on itself (the file in its own data folder); to be reviewed against "the DBA is
  in charge" once it is in use ("let's see where this leads to"). Alternative discussed: remove it
  and rely on identity, the re-check in the Build, explicit confirmation and the production label.
- passed (test 8): run with view public.demovw4: listed, STOPPED with the advice, exit code 5,
  nothing written; with --drop-dependents: "--drop-dependents: 1 object(s) ... (accepted by
  robert)", Build in 12 s, exit code 0. Audit report ni_nibsec_20261218_102708 (.txt, .md,
  .json): source and target identity, "Objects in other schemas dropped: 1 dropped, accepted by
  robert (--drop-dependents on the command line): view public.demovw4" (checked on the stick).
- still to test: a target on PostgreSQL 15 (test 9).
Fixes for the next build (found in Robert's test; all four built 2026-12-18, on the stick, to test):
- a. Build confirmation layout: the list of objects in other schemas and the reason above the
  schema-name field (confirm last); an empty reason or a wrong name shown in the dialog itself,
  which stays open (now it closes and everything must be typed again).
- b. Error text after "The build stopped before changing anything.": capitalise the first letter
  of the wrapped message ("Since the confirmation ..."). And no double "not changed" (test 5:
  "...the target was not changed." above "...; nothing was changed"): the detail without its own
  "nothing was changed" when the heading already says it; the DROP statement left out of the
  message for a busy schema (it is in the Log).
- c. Take the target locks at the start of the Build, before the selection on the source: the
  losing run now stops only after the whole selection (8 s here, minutes on large schemas) and
  loads the source for nothing. Open the target transaction and lock first, then select and copy.
- d. Run log and audit report names only go down to the second: two runs in the same second
  wrote into the same run log (ni_nibsec_20261218_100809_run.log, opened for appending, lines
  mixed). Add _2, _3 when the name is taken (as detailLogName does); same for audit reports.
  Belongs with DATA-004 (item 18), but fixed in the next build.
  Built: a. the confirmation is its own dialog: text, objects in other schemas, reason, then the
  schema name last; an empty reason or a wrong name shown in red in the dialog, which stays open
  (Enter in the name field = Build). b. no "nothing was changed" in the messages themselves (the
  heading says it), the first letter capitalised in the dialog (capFirst), the busy-schema message
  without the DROP statement. c. BuildWithData opens the target transaction first: locks (and
  idle_in_transaction_session_timeout = 0 for that transaction) and the full target check before
  the selection; both again right before the DROP. d. uniqueBase: run log (with its detailed
  log) and audit report get _2, _3 when the name of that second is taken. 196 specs (168 + 24 + 4).
  Files: ui_build.go, targetguard.go, targetguard_test.go, build.go, pg.go, audit.go, cli.go,
  docs/usage/gui.md, docs/developer/testing.md.
  Tested by Robert 2026-12-18: a. passed (order, red lines, dialog stays open, Enter builds);
  b. passed (stop message without double "not changed"; stopped at 0%, before the selection);
  c. passed (second run stopped at 10:51:59, one second after the start, before the selection);
  d. FAILED: both runs named the same run log (ni_nibsec_20261218_105158_run.log): a race, both
  checked "exists?" before either created the file. Fixed 2026-12-18: createUnique claims the
  name with O_CREATE|O_EXCL (run log: the .log; audit report: the .json), _2, _3 on a clash;
  spec with 20 goroutines at once (also under -race). 197 specs (169 + 24 + 4). Files:
  targetguard.go, targetguard_test.go, cli.go, audit.go. Retested by Robert 2026-12-18: two runs
  at 10:55:09: ni_nibsec_20261218_105509_run.log and ..._run_2.log; the second stopped at
  10:55:10. Passed. Group 1 with fixes a–d done; open: a target on PostgreSQL 15 (test 9).

10. **SEC-001 – GUI allows copying unmasked data** (review: high; fix agreed with Robert 2026-12-18,
    built 2026-12-18 (group 2; 218 specs pass), to test by Robert, release 1.5.0)
    Finding: the CLI stops on sensitive-looking columns without a working rule (exit 2) and on a
    changed masking policy (exit 3); the GUI only warns (Build confirmation, Log) and builds.
    Principle kept: the DBA is in charge, always. No hard block; instead every exception is
    explicit and recorded (the review's own advice: an exception needs a stated reason).
    Fix:
    - One shared release check (mask.go, e.g. releaseCheck(masker, profile, policy)) used by
      GUI and CLI. Problems: sensitive-looking column without a rule; a rule that cannot be
      applied (type, unknown method, missing locale); policy changed since the profile was
      saved. Warning only: Detect never run.
    - GUI: on problems the Build confirmation lists them with *Fix first* (to the Masking tab)
      or *Build anyway*, which needs a typed reason (required). The reason, OS user and the
      columns go into the Log and the audit report ("Built with N sensitive-looking columns
      unmasked, accepted by <user>: <reason>"). Same for a changed policy.
    - Keep needs a reason (also via Set method...); Keep with a reason is a documented decision
      and is not a problem for the check (settles the Keep point of item 6).
    - CLI unchanged: it stops (no one there to give a reason); the DBA decides beforehand in the
      window (Keep with a reason) and saves the profile.
    - Answer to "preferably approval": a second person is an organisational step, via the
      approval table of the audit report.
    Specs: the shared check (each problem kind, Keep with/without reason, policy change), GUI and
    CLI giving the same result, the override in the audit report.

11. **SEC-002 – DROP SCHEMA CASCADE can remove objects outside the target** (review: high; fix agreed
    with Robert 2026-12-18; built 2026-12-18 (group 1), on the stick, to test; release 1.5.0)
    Finding: Build runs DROP SCHEMA IF EXISTS <target> CASCADE (build.go 166–174); dependent
    objects in other schemas (views, FKs, column defaults, functions) go too. The confirmation
    warns in general, but nothing checks which objects are hit.
    Principle kept: the DBA is in charge; nothing is dropped unseen.
    Fix:
    - Dependency check: a query on pg_depend that follows what CASCADE would take (from the
      objects of the target schemas, recursive, incl. view chains and the view behind its rule),
      pg_identify_object for kind, schema and name; everything outside the target schemas is
      listed ("view reporting.v_orders", "FK sales.fk_x on sales.x", "default of sales.x.id").
      Tested against PostgreSQL 16 in the sandbox (views, chains, FKs, defaults, functions).
    - Checked twice: at the target check (Log: "N objects in other schemas depend on it") and
      inside the Build transaction right before the DROP; anything new since the confirmation
      stops the Build, nothing changed.
    - GUI: with external objects the Build confirmation lists them: *Cancel* or *Drop them too*
      with a typed reason (required); reason, OS user and the objects in the Log and the audit
      report. Without external objects: unchanged.
    - CLI: stops with exit code 5 and the list, unless --drop-dependents is given (the DBA's
      decision in advance; recorded in the run log and the audit report).
    - Registered targets (optional, "production protection"): targets.json in the shared data
      folder with allowed host:port/database/schema patterns (e.g. 10.0.0.3:5432/nibble_test/ni_*);
      when present, Build (GUI and CLI) refuses any other target; absent: unchanged. Kept by the
      administrator, not by the tool.
    - Structure SQL (ddl.go 1136, text only): a comment above the DROP naming the external
      objects, if any.
    Specs: the dependency query (in the sandbox database), the list in the confirmation, the
    second check in the transaction, exit code 5 and --drop-dependents, targets.json matching.

12. **SEC-003 – Target validation not repeated on the Build connection** (review: high; fix agreed
    with Robert 2026-12-18; built 2026-12-18 (group 1), on the stick, to test; release 1.5.0)
    Finding: the "same database" fingerprint is pg_postmaster_start_time() + database OID
    (pg.go 38–48); the target is checked once per session and the Build opens a new connection
    (BuildTarget, pg.go 1035) without checking again. A restart, DNS change, PgBouncer routing
    or failover between check and Build invalidates the check.
    Found while checking (worse): a restart between the source and the target check changes the
    fingerprint, so "same database" is missed and the rule "target is not a source schema"
    (pg.go 205–212) is skipped: with equal names the Build would drop the source schema.
    Fix:
    - Identity = system_identifier (pg_control_system(), survives restarts, kept by a promoted
      standby) + database OID + name, instead of the start time. Readable without special
      rights (checked on PostgreSQL 16). Fail safe: when it cannot be read, source and target
      count as possibly the same database, so "not a source schema" always applies.
    - Checked again inside the Build transaction, before the first destructive statement, on
      the Build connection itself: same identity as confirmed, target schemas still not source
      schemas; the same on the Build's source connection. Any difference: stop, nothing
      changed. Inside the transaction so PgBouncer (transaction mode) gives check and DROP the
      same server session.
    - Optional environment label set by the DBA: ALTER DATABASE x SET
      pgtestbuilder.environment = 'production' | 'test' (read with current_setting(..., true));
      a Build into a database labelled production is refused; labels in the checks, the Log and
      the audit report. With targets.json (item 11) this covers "host and port are not enough".
    - Audit report: source and target identity (cluster identifier, database).
    Specs: identity equal after a restart (start time differs, system_identifier not), the fail
    safe, the recheck in the transaction (identity changed → stop), the production label refused.

13. **SEC-004 – Shared profiles can be changed by other users** (review: high; decided with Robert
    2026-12-18: accepted risk, by design; two light measures built 2026-12-18 (group 4), to test by Robert, release 1.5.0)
    Finding: the shared data folder (775/664, umask 002) lets every group member change
    profiles and the policy; a scheduled `run` uses the profile as it is, with the runner's
    credentials.
    Answer to the reviewer: working together on shared profiles is a core part of the design.
    The data folder is meant for one group of equal, trusted DBAs; the organisation confines it
    to that group, and that group already has full PostgreSQL access (psql) to the databases
    concerned. A changed profile gives no rights beyond what those users already have (the
    review itself: "lower risk with only equal, fully trusted DBAs").
    Not built: approval of run profiles in a private store (proposed, rejected by Robert:
    against the shared way of working, no real gain).
    Light measures:
    - `run` warns in the run log when the profile or the policy is writable by users outside
      the group (world-writable, or another group), a folder setup against the design.
    - The profile records who saved it last and when (saved_by, saved_at); the audit report
      shows it.
    Specs: the warning (world-writable, other group, fine), saved_by/saved_at saved and loaded,
    in the audit report.

14. **SEC-005 – SSL default is prefer** (review: medium; fix agreed with Robert 2026-12-18, built 2026-12-18 (groups 3/4), to test by Robert,
    release 1.5.0; takes over item 1, certificates)
    Finding: the login form starts at sslmode prefer (ui_login.go 37): encryption not enforced,
    server identity not checked. Also: no verify-ca, no CA certificate field (verify-full only
    works with a CA in the computer's trust store).
    Fix:
    - New logins start at verify-full; localhost, 127.0.0.1 and ::1 start at prefer (Robert: yes).
    - Login form and profile: CA certificate (sslrootcert; without it the trust store), client
      certificate and key (sslcert, sslkey): paths only, no secrets. verify-ca added to the list.
    - A deviation is allowed but explicit: disable / prefer / require for a network host gives a
      ⚠ line in the checks and the Log ("connection not verified (sslmode prefer) ...").
    - Audit report per connection: sslmode, encrypted yes/no and TLS version (pg_stat_ssl of the
      own session), server identity verified yes/no.
    - Existing profiles: no migration (Robert: not in production yet); a saved sslmode is used
      as saved, with the ⚠ when not verified.
    - CLI: the profile's setting; a deviation gives the same warning in the run log and the audit
      report, no stop (the DBA's saved decision).
    Specs: default per host (network / localhost), the warning per mode, the connection URL with
    the certificate paths, the audit lines.

15. **DATA-001 – Content detection can miss personal data** (review: high; fix agreed with Robert
    2026-12-18, built 2026-12-18 (group 2; 218 specs pass), to test by Robert, release 1.5.0)
    Finding: a detector marks a column only above its minimum share (30% for JSON and free
    text, per detector in the policy otherwise); text is read up to 4,000 characters; Detect is
    not required in GUI or CLI. Found while checking: the sample is SELECT … LIMIT 1000, the
    first rows as stored, not a random sample.
    Fix:
    - Always: random sample with TABLESAMPLE BERNOULLI (percentage from the table size, ~1,000
      rows spread over the table); the 4,000-character limit becomes a policy setting (default
      unchanged).
    - Strict privacy mode: a policy setting, organisation-wide (Robert: policy). When on, the
      release check (item 10, SEC-001) gets three extra problems: Detect never ran; columns
      added or changed in type since the last Detect (fingerprint of columns and types);
      columns of copied tables without an explicit decision (a method, Keep with a reason, or
      Not sensitive; key columns too; Set method... makes it doable). Via SEC-001: GUI *Fix
      first* / *Build anyway* with a reason, CLI stops.
    - "Possibly sensitive", only in strict mode (Robert): hits below the minimum share but above
      a floor in the policy (e.g. 3 values or 1%) mark the column as "possibly <category>" with
      the reason; it then needs a decision.
    - Audit report: detection coverage (sampled rows and method per table, thresholds, strict
      mode on/off) and the statement that detection supports the DBA's classification and does
      not prove anything by itself.
    Specs: the sample SQL, the column fingerprint and "changed since Detect", the three strict
    problems, "possibly" only in strict mode, the audit lines.

16. **DATA-002 – Masking of free text and JSON is not complete** (review: high; fix agreed with
    Robert 2026-12-18, built 2026-12-18 (group 2; 218 specs pass), to test by Robert, release 1.5.0)
    Finding: ptb_scrub replaces only what matches a pattern; text without digits or @ is
    returned unchanged ("Jan Jansen is absent because of a medical treatment"). JSON auto:
    strings under unknown keys get scrub, numbers under unknown keys are kept. The default
    policy gives free_text scrub (policy.go 170) and the audit report counts such a column as
    masked.
    Fix:
    - Audit report: scrub and automatic JSON get their own status "partially masked" ("pattern
      replacement only; names and other text are kept"), counted and listed apart.
    - Default policy: free_text → lorem (Robert: yes); scrub stays a deliberate choice.
    - Default policy: json_pii → JSON allowlist with an empty list (Robert: allowlist), i.e.
      everything replaced, structure kept.
    - New JSON mode "allowlist" next to automatic and paths: listed paths kept as they are, all
      other strings lorem, all other numbers null.
    - Name detectors for free_text extended: medical (diagnose, behandeling, medisch, verzuim,
      ziekte), HR (beoordeling, functioneringsgesprek, evaluatie), financial (schuld, beslag),
      with English and German equivalents.
    - Strict privacy mode (item 15): scrub and automatic JSON count as a problem in the release
      check unless the DBA gives a reason (as Keep).
    - No migration (not in production); existing default.json files get the change through the
      policy-change window.
    Specs: the partially-masked status and audit lines, the new defaults, the allowlist (kept
    paths, strings lorem, numbers null, empty list = all, nested objects and arrays), the new
    name detectors, strict mode with scrub.

17. **DATA-003 – Detailed logging can contain confidential data** (review: high; fix agreed with
    Robert 2026-12-18, built 2026-12-18 (groups 3/4), to test by Robert, release 1.5.0)
    Finding: the detailed log writes every PostgreSQL error field (dbErrorText, dlog.go 403–425):
    Detail and Where can hold data values ("Key (email)=(...) already exists", COPY context).
    Found while checking: class-22 messages hold the value itself (also in the normal Log and
    the run log); bodies of functions, views, triggers and policies copied from the source are
    logged in full (literals, e.g. a dblink connection string with a password); in the shared
    folder logs are 664/775, readable by every user of the computer.
    Fix:
    - One central filter for database errors (Log, run log, detailed log, audit report): kept
      SQLSTATE, severity, message, schema/table/column/constraint names, position; Detail and
      Where left out ("detail withheld: may contain data values"); class 22: quoted values in the
      message replaced by "…".
    - SQL of copied objects shortened in the log: first line and object name, "(body 1.4 KB not
      logged)"; pgTestBuilder's own SQL stays in full (no data; parameters only counted).
    - Diagnostic mode (Robert: agreed): tick box *Include error details and full SQL (may contain
      data values)* under *Detailed log to file*, off at every start; --log diagnostic on the
      command line. Confirmation when ticked; file ..._DIAGNOSTIC.log, mode 0600 (only the user,
      also in the shared folder), first line "# DIAGNOSTIC: may contain data values; do not
      share"; at closing keep or delete, default delete. Log: "Diagnostic logging on (by user)";
      audit report: "Diagnostic logging was on: <file>". The log analyser's report is filtered
      as a normal log.
    - File rights group-only (Robert: yes): in the shared folder logs, audit reports and profiles
      0770 (folders) / 0660 (files), umask 007; personal folder 0700 / 0600.
    - Documentation: "never data values" replaced by an exact description per mode.
    Specs: the error filter (detail, where, class 22 message, names kept), the shortened DDL,
    diagnostic file name, mode and header, the new rights.

18. **DATA-004 – File names can point outside the audit folder** (review: medium; fix agreed with
    Robert 2026-12-18, built 2026-12-18 (groups 3/4), to test by Robert, release 1.5.0)
    Finding: profiles have a safe file name (profile.go 88), but audit reports (audit.go 264) and
    the CLI run log (cli.go 257) take their name straight from the target schema, a quoted
    identifier that can hold / \ : or .. (e.g. "../../tmp/x"). The detailed log (dlog.go 339)
    filters only part of the OS user name. Three different ways.
    Fix:
    - One central safe file name function for profiles, audit reports (.txt .md .pdf .json), run
      logs, detailed and diagnostic logs and log-analysis reports: only A–Z a–z 0–9 . _ + -
      kept, other runs become -, no leading dot, no "..", at most 150 characters, Windows
      reserved names (CON, NUL, COM1, ...) get a leading _.
    - A safe join: folder + name must lie inside the folder after joining; otherwise nothing is
      written and the Log says why.
    - No writing through a symbolic link in the data folder (Lstat before writing; refused).
    Specs: names with / \ .. : a leading dot, very long names, reserved Windows names, a symbolic
    link: each stays inside the folder or is refused; existing names unchanged where safe.

19. **BUG-001 – PostgreSQL 15 compatibility error** (review: medium; fix agreed with Robert
    2026-12-18; built 2026-12-18 (group 1), on the stick, to test on a PostgreSQL 15 server; CI
    matrix waits for item 5 phase 2; release 1.5.0)
    Finding: the target check uses pg_has_role(current_user, $1, 'SET') (pg.go 259–265); 'SET'
    exists from PostgreSQL 16 on. On 15 the query fails ("unrecognized privilege type"), so the
    whole target check stops: a PostgreSQL 15 target cannot be used, while 15 is documented as
    supported. Tested so far: 16 (sandbox) and 18 (Robert's servers) only.
    Fix:
    - Version-dependent: 'SET' from 16, 'MEMBER' on 15 (the target version is known there).
    - Review all version-specific SQL for 15–17: catalog queries, masking functions
      (regexp_substr needs 15), and the new queries of items 12, 14, 15 (pg_control_system,
      pg_stat_ssl, TABLESAMPLE): a version guard or confirmed on 15.
    - CI: the database specs (item 5, phase 2) against PostgreSQL 15, 16, 17 and 18 as service
      containers on every pull request; until then a spec on the query chosen per version.
      Item 5 phase 2 is now needed; the skip/fail question only remains for go test locally.
    - Test: the sandbox has 16 only (no internet to install 15); Robert checks on a 15 server or
      container before the release.
    Specs: the role query per version (15, 16, 18).

20. **BUG-002 – Advisory locking insufficient for overlapping schema sets** (review: medium; fix
    agreed with Robert 2026-12-18; built 2026-12-18 (group 1), on the stick, to test; release 1.5.0)
    Finding: one advisory lock on the joined sorted list of target schemas (build.go 158): Builds
    into a,b and b,c get different keys and both pass. The second then waits (no limit) at DROP
    SCHEMA b and overwrites the first one's result without warning.
    Fix:
    - One lock per target schema, in sorted order, at the start of the Build transaction:
      pg_try_advisory_xact_lock(<pgTestBuilder key>, hashtext(<schema>)) (two-number form, a fixed
      key for pgTestBuilder; advisory locks are per database).
    - A schema already locked: stop at once ("another Build into schema b is running"), nothing
      changed; the rollback releases the locks taken; try-locks in fixed order: no deadlock.
    - SET LOCAL lock_timeout = '30s' for the DROP: a target held by another session stops the
      Build with a clear message instead of hanging.
    Specs (sandbox database): overlapping sets (second stops, names the schema), separate sets
    side by side, the lock_timeout message.

21. **BUG-003 – SQL definitions rewritten with regular expressions** (review: medium; fix agreed
    with Robert 2026-12-18, built 2026-12-18 (groups 3/4), to test by Robert, release 1.5.0)
    Finding: schema references in functions, triggers, views and other definitions are rewritten
    by plain text replacement (ddl.go 1092–1121, 566–582, 850–875), without telling identifiers,
    literals, comments and dynamic SQL apart. Too much: every literal 'nibble' in a body is
    replaced (IF v_app = 'nibble' changes logic), also in strings and comments. Too little:
    dynamic SQL (EXECUTE ... || v_schema ..., format('%I.%I', s, t)) is not seen; in the same
    database a test function can keep writing into the production schema.
    Fix:
    - Syntax-aware rewriting with a small SQL lexer: identifiers (plain, quoted), literals ('…',
      E'…', $$…$$ / $x$…$x$, function bodies lexed as code), comments (--, nested /* */). Only an
      identifier src followed by . is replaced; literals only in SET search_path and
      'src'::regnamespace; comments left alone.
    - Leftover check after rewriting: every copied definition scanned for any mention of a source
      schema (identifier or literal); each hit a line in the Log and the audit report ("function
      ni_nibble.f: string literal still mentions source schema nibble (line 12)").
    - Dynamic SQL listed for review: bodies with EXECUTE, format(, quote_ident( or dblink listed
      in the audit report as "contains dynamic SQL: review separately".
    - Same database as the source: leftovers are warnings (Robert: warnings, not a release-check
      problem), shown in the Build confirmation, the Log and the audit report.
    Specs: the lexer (literals, E'' escapes, nested dollar quotes, comments, quoted identifiers),
    the rewriting (identifier yes, IF literal no, comment no, search_path yes), leftover check,
    dynamic SQL detection; a sandbox database test with functions, views and triggers.

22. **BUG-004 – Structure only treated differently in GUI and CLI** (review: low; checked with
    Robert 2026-12-18: no behavioural difference; cleanup built 2026-12-18 (group 4), release 1.5.0)
    Finding: the CLI excludes tables without copied rows from masking (CopiesRows); the GUI would
    only exclude Ignore tables (ui_masking.go 645).
    Checked: the GUI uses u.tableIgnored(t), which despite its name returns !Class.CopiesRows()
    (ui_masking.go 211–215): Ignore and Structure only, since 1.4.2; the same function in the
    Masking tab list, bulk actions, policy changes and Detect. The reviewer was misled by the
    name.
    Cleanup: tableIgnored renamed tableGetsNoRows; one shared function tableCopiesRows(choices,
    table) for GUI and CLI (also used by the release check of item 10).
    Spec: a profile with an Ignore and a Structure only table holding a sensitive-looking column:
    the masking built the GUI way and the CLI way is the same; neither table counts as a problem.

## Released (latest first)

**Released: pgTestBuilder 1.5.1** (frozen 2026-12-21, `releases/pgTestBuilder/1.5.1/`, see
`RELEASE-1.5.1.md`). The fixes and improvements from Robert's tests of 1.5.0 (see "After the freeze
of 1.5.0"): JSON path check and full JSON preview, "Changed by pgTestBuilder" in the audit report,
data folder ⚠ with the chmod command, no file name starting with "-", Enter-Enter, Detect-again
summary and CLI advice, ⚠ / ✗ on check lines, Dutch plate false positive, Policy line on Save, JSON
window, and the post-freeze fixes. Source archive 139 entries / 96 Go files, identical to the tested
working copy; default policy of 1.5.0 (without strict_privacy) in the archive. 266 specs. Packages,
shasum and git: Robert. Still open: CLI run log marks and the new data folder wording (not seen),
SSL verify-full, PostgreSQL 15 tester, CI matrix 15-18.

**Released: pgTestBuilder 1.5.0** (frozen 2026-12-18, `releases/pgTestBuilder/1.5.0/`, see
`RELEASE-1.5.0.md`; 1.4.3 unchanged). In it: the answers to the code review (items 10-22), the
superuser warning (item 23) and the shorter checks window. 258 specs.

**Released: pgTestBuilder 1.4.3** (frozen 2026-12-11, `releases/pgTestBuilder/1.4.3/`, see
`RELEASE-1.4.3.md`; 1.4.2 unchanged in `releases/pgTestBuilder/1.4.2/`). In it: unique-safe masking
on UNIQUE columns, the counter option and fake_username. Checked in the sandbox against
PostgreSQL 16; the counter tested by Robert in a Build. Also tested by Robert 2026-12-11 in the
app: Fake username on a login column, the automatic numbering on a UNIQUE column without a counter
and Type4Type one-to-one on a UNIQUE column ("they seem fine"): all done. Packages built by Robert 2026-12-11, SHA256SUMS over all 5 files
(checked); the Linux program says "pgTestBuilder 1.4.3" (checked in the sandbox); sources in
Robert's git.
Build by Robert 2026-12-11 15:25 with 1.4.3 (nibsec_his, a column employees.login added by him):
employees.login detected as username and masked with fake_username (28 rows); not UNIQUE in the
source, so no numbering note. 0 NOT masked, Foreign keys NOT VALID "none".
Then with real logins in four shapes (jjansen, jan.jansen, j.jansen, JJANSEN, plus the id): the
target follows the shape of each original ("ekaya", "finn.gerritsen", "n.brouwer", "SHOEKSTRA"),
surnames with a space joined ("ivanbeek", "s.vandijk"), the digits of the original not copied;
all 28 different. Fake username tested in the app.
Counter on employees.first_name (Robert): "Sander 01" ... "Priya 27", two digits for 27 rows, in a
random order; Joost 14/15/16 and Johanna 17/18/19 kept apart by the counter. Seen in the same
table: employee_number (E00024) and employee_code (pgdemo's code) are copied unmasked, not
detected; that stays so (Robert: the DBA chooses wisely, see Decided not to build).

- **Unique-safe masking on UNIQUE columns** (design agreed with Robert 2026-12-11, built and tested for 1.4.3;
   was "Unique-safe fake_company", parked 2026-11-18)
   Problem: on a single-column UNIQUE column a method that can give two rows the same value
   makes the Build fail, so pgTestBuilder falls back to key_map (format-preserving but
   unreadable: "Cwmlsepdv Rrbmi G.X.") or only warns. Seen with company names, person names,
   logins and Type4Type. Plain Type4Type draws at random per value: duplicates come early (4
   digits: 50% after ~120 rows; ABC-123: after ~5,000; 8 digits: after ~12,000).
   Design:
   - Names, company, address parts (fake_first_name, fake_last_name, fake_full_name,
     fake_company, fake_street, fake_city, fake_address): number the duplicates within the
     copied table. The first of each fake value stays, the next get a number, ordered by the
     original value (row_number() OVER (PARTITION BY fake value ORDER BY original)), so the same
     seed and data give the same result; generated names have no digits, so a numbered value
     never meets a plain one. Company: before the legal form ("Jansen Bouw 2 B.V."); names and
     address parts: " 2" at the end ("Jan Jansen 2"). Cost: a sort of the copied rows of that
     table (noticeable only for millions of rows).
   - New method fake_username for logins, with a new category username (column names username,
     user_name, login, gebruikersnaam, account_name; added to existing policy files the way
     earlier detectors were): from a fake first and last name in the shape of the original
     (jjansen, jan.jansen, jansen.j); duplicates get digits attached ("jjansen2").
   - Type4Type: on a UNIQUE column it switches by itself to its one-to-one form (ptb_fpe, as
     key_map uses: digits stay digits, A-Z / a-z stay, other characters stay, same length): a
     permutation within the format, so never a duplicate (the originals prove the format has
     room enough; Robert: "the same format CAN hold an equal amount of data"). Rule and
     suggestion stay Type4Type; status "masked: Type4Type (one-to-one: column is UNIQUE)".
     Difference: letters with accents stay as they are in the one-to-one form.
   - Stays as is: BSN, IBAN, national ID (key_map with their format, valid numbers); phone,
     postcode, IP, partial (key_map, one-to-one, same format); key columns always key_map
     (consistent across tables).
   - Suggestions: UNIQUE name, company and login columns get their own method (unique-safe)
     instead of key_map; existing profiles keep key_map until changed or Reset to suggestions.
   - Not covered: composite UNIQUE keys and expression indexes (e.g. lower(name)).
   - Proposed, to confirm when building: the number format above (space for names, attached
     for usernames); column names like `user` or `account` do not count as login (often a
     reference or a type).
   - Specs for the SQL and the suggestion; checked against PostgreSQL before delivery.
   Built 2026-12-11 for 1.4.3 (Robert: "lets build and test this first"; the proposals taken: a
   space before the number for names, attached for logins; user / account are not logins).
   `mask.go`: ptb_fake_username (jjansen, jan.jansen, j.jansen, jansen.j; capitals stay;
   name@... → @example.invalid; other locales user_<hex>), ptb_nth (the numbering), the
   unique-safe expressions in exprFor (numbered: row_number() OVER (PARTITION BY stem ORDER BY
   original); Type4Type: ptb_fpe), notes "column is UNIQUE: equal values get a number" /
   "one-to-one: column is UNIQUE" and the audit option "unique". `policy.go`: method
   fake_username, category username, detector on exact names (first in the list; added in memory
   to a policy file without it, with a line in the Log). `policydiff.go`: the suggestion keeps a
   unique-safe method on a UNIQUE column. `build/VERSION` 1.4.3.
   Found while testing: with a length limit (varchar(30)) two different long names could both
   become "van der Heijden Installatie 2" after shortening; fixed by grouping on the stem (the
   value cut to leave room for " 999999"): the first of a group keeps its value, the next get the
   number before the legal form if it fits, else after the stem.
   Checked in the sandbox (PostgreSQL 16, 5,000 suppliers, company_name varchar(30), username,
   contact_name and code UNIQUE): all four unique (5,000 of 5,000), max 30 characters, the
   same result on a second run, and all rows load into a table with the UNIQUE constraints.
   43% of the company names got a number (the NL list has 12 trade words: a longer list in the
   locale file would make that less). Specs: 5 new, 143 in all; a bug put in on purpose was
   caught.
   Counter option (Robert 2026-12-11: "add a counter to certain masking types"; his choices: keep
   both, zero-padded to the expected rows, also in Set method): a rule option "counter": true
   for the name, company, address and login methods. Every value gets a number at the same
   place as the numbering ("Jansen Bouw 0042 B.V.", "Jan Jansen 0042", "jjansen0042"),
   zero-padded to the digits of the number of copied rows, in a random order fixed by the Build
   key (not the order of the originals, which would tell their sort order); also on columns that
   are not UNIQUE (composite keys, lower(name), a test that looks up by name). It wins over the
   numbering. Method window: checkbox "Add a counter (every value unique)" (only for those
   methods); the Method button shows "+ counter"; Set method has the same checkbox; note
   "counter: every value unique", audit option "counter". Checked in the sandbox (PostgreSQL 16,
   5,000 rows): company_name varchar(30) and city (not UNIQUE) both 5,000 of 5,000 unique, 4
   digits, max 30 characters. Specs: 3 new, 146 in all; a bug put in on purpose was caught.
   Robert's first look 2026-12-11 (customers.name + counter): the Status showed a ⚠ before the
   (informative) counter note and "Fake company name + counter" did not fit in the Method
   column. Fixed: notes about uniqueness and the counter no longer get ⚠ (infoNote; other notes
   still do); Method column 200 → 250 (Detected 340 → 300). Spec added (147 in all).
   Tested by Robert 2026-12-11 (nibsec_his → ni_nibsec_his, customers.name Fake company name +
   counter, 15 customers copied): "Vermeulen Handel 01 V.O.F." ... "Vermeulen Techniek 15
   V.O.F.": two digits for 15 rows, before the legal form, in a random order (not that of id
   or the originals), all unique; "Vermeulen Techniek" twice (14 and 15) kept apart by the
   counter.

**Released: pgTestBuilder 1.4.2** (frozen 2026-12-11, `releases/pgTestBuilder/1.4.2/`, see
`RELEASE-1.4.2.md`; 1.4.1 unchanged in `releases/pgTestBuilder/1.4.1/`). In it (tested by Robert,
except the virtual FK fix, which is covered by a spec). Packages built by Robert 2026-12-11, SHA256SUMS
over all 5 files (checked); the Linux program says "pgTestBuilder 1.4.2" (checked in the sandbox);
sources in Robert's git. Contents: Set method / Reset to suggestions / No masking on the Masking tab, the class Structure
only, the reachability check, the Structure SQL window fixed for large schemas, no virtual FK
suggestion of a column to itself, and the Ginkgo tests (phase 1, 138 specs). The items:

- **Masking tab: "Reset to suggestions" and "No masking for shown columns"** (design approved by
   Robert 2026-12-01, built 2026-12-01 for 1.4.2 in `ui_maskbulk.go`, tested by Robert 2026-12-01: both buttons work; `build/VERSION` is
   1.4.2)
   Robert's questions: a bulk button like *Set class for shown tables...* on the Tables tab; and
   how to return to the default after changes. *Detect* + *Apply suggestions* does not do that:
   Apply only fills columns without a rule, and *Update N rules* after a Detect only lists rules
   that still follow the old suggestion.
   Design:
   - Two buttons next to *Apply suggestions*, both acting on the **shown columns** (the filter
     plus *Only sensitive*; an empty filter = all columns), ignored tables left out, both with a
     confirmation first (Cancel changes nothing), every change in the Log, profile "unsaved
     changes" (undo = close without saving or reload the profile).
   - **Reset to suggestions...**: the shown columns get what the policy suggests, own choices
     overwritten. Sensitive-looking: the suggested method (key-safe on key columns, `key_map` on
     UNIQUE columns where needed); not sensitive-looking: the rule is removed; sensitive-looking
     without a fitting method: the rule is removed (⚠ copied unmasked, as after Apply).
     Confirmation e.g. "Reset 40 shown columns: 6 rules change, 2 rules removed
     (customers.nickname, ...), 32 unchanged". Detect results are not touched (run Detect again
     for those).
   - **No masking for shown columns...**: removes the rule of every shown column, after a
     warning: "No masking for 15 shown columns. 9 of them look sensitive (customers.email,
     persons.bsn, ...): their data will be copied unmasked into the target. 3 are key columns:
     their whole key group is no longer masked. [Cancel] [Remove masking]". When none looks
     sensitive, a short confirmation. The audit report and the release check still show those
     columns as copied unmasked.
   - Not built at first: one method for many columns at once (makes little sense, e.g. fake
     postcode on every column). Reversed 2026-12-11 after a real case, see item 10.

- **Virtual FK suggestion pointing a column to itself** (found by Robert 2026-12-01, fixed for
   1.4.2 in `vfk.go`, to test): `employees(employee_code) -> employees(employee_code)` was
   suggested, because `employee_code` ends in `_code` and is a unique key of `employees` itself.
   Now a column that is its own table's unique key is not suggested; real self references
   (`employees.manager_employee_id -> employees.id`) still are. Checked in the sandbox.

- **Structure SQL window froze on a large schema** (found by Robert 2026-12-10 on Windows, krdba:
   824 functions, 1569 grants, ...; fixed for 1.4.2 in `ui_build.go`, to test)
   The whole script went into one editable text box, which lays out all its text before it can
   draw: the window stopped responding. Now up to 3,000 lines / 200 KB the text box as before;
   larger scripts in a list that only draws the lines in view ("N lines (X MB): shown read-only;
   Copy to clipboard or Save as... gives the whole script"). The warnings ("function ...: check
   the body") also in such a list. Compiles for Windows, macOS and Linux; the specs still pass.
   Tested by Robert 2026-12-11 on Windows (krdba): fine.

- **Masking tab: "Set method for shown columns..."** (Robert 2026-12-11: the first customer has
   one lock column in all 128 tables; built 2026-12-11 for 1.4.2 in `ui_maskbulk.go`, to test)
   A third bulk button next to Reset and No masking, on the shown columns (filter plus *Only
   sensitive-looking*, tables without rows left out). The list offers every method that fits at
   least one shown column with the count ("Not sensitive (fits 128 of 128)"); the key methods
   (key_map, key_hash) are left out (they change whole key groups, they stay per column).
   Columns the method does not fit are skipped and named (key column, type, NOT NULL); the
   confirmation gives the counts (changed, overwritten, already so, skipped) and warns for Keep /
   Not sensitive (copied unmasked). The policy's options are used when the method is the one of
   the column's category; JSON columns get the method without paths.
   Tested by Robert 2026-12-11 (filter "name": 9 columns → Fake last name). Layout of the
   Masking tab tidied the same day (too narrow and cluttered): row 1 policy, locale, Reload
   policy, New locale; row 2 the filter at full width with Only sensitive; row 3 Detect, Apply
   suggestions, Preview and, on the right, "Shown columns:" Set method..., Reset to
   suggestions..., No masking... (shorter names; the confirmations still say "shown columns").
   New layout checked by Robert 2026-12-11 on the Mac (nibsec_mdm): done.
   Open question (Robert 2026-12-11, left as is for now, to decide after some runs): is "No
   masking..." still needed next to Set method? Keep / Not sensitive are documented decisions
   (audit: "Kept by the DBA" with reason, "Marked not sensitive"); no rule is a gap (⚠ NOT
   masked, release check). Options: (A) remove the button; (B) remove it, "— No rule (remove) —"
   as first item of Set method. Also: Keep via Set method has no reason (empty in the audit);
   ask for one?

- **Table class "Structure only"** (Robert 2026-12-11, his name "DDL only", window name
   "Structure only"; design approved: foreign keys to it NOT VALID, between Parent only and
   Ignore; built 2026-12-11 for 1.4.2, to test)
   The table is created in the target with its whole structure, without rows. Selection: no
   rows, nothing followed through it (like Ignore). Structure plan: its own foreign keys as
   usual; foreign keys from tables with rows to it get NOT VALID (existing rows not checked, new
   rows are), with a skip reason so a failure is a warning (NOT VALID on a partitioned table
   before PostgreSQL 18; NOT ENFORCED keys left as they are); counted as "foreign key (NOT
   VALID)" in the plan summary. Sequences keep the source value. Masking, Detect and the virtual
   FK suggestions skip it (as Ignore). Preview: "N structure only (...)" in the summary, and per
   child table "N rows point to Structure only table X (foreign key F): copied unchanged; the
   foreign key is created NOT VALID (new rows are checked)". Relationships tab: its keys
   "not followed (Structure only)" (" : created NOT VALID" for those to it). Tables tab summary
   counts it; audit report "structure only (no rows)"; profile and command line as the other
   classes (`ReadStructurePlan` and the command line's build get the list).
   Specs: 130 in all (classify, ddl_test.go, mask); three bugs put in on purpose were caught.
   Run by Robert 2026-12-11 with the real Ginkgo (`ginkgo -r -v`): 126 + 4 specs passed.
   Tested by Robert 2026-12-11 (nibsec_his → ni_nibsec_his, 5 his_ tables Structure only): Build
   8 s, the his_ tables "structure only (no rows)" with 0 rows, their columns not masked and no
   false warning (0 NOT masked). Gap found: the audit report did not name the NOT VALID foreign
   keys (promised in the design). Added the same day: row "Foreign keys NOT VALID" in the Build
   details (text, Markdown, PDF, JSON `not_valid_foreign_keys`, template `{{not_valid_fks}}`):
   "none", or the keys created NOT VALID and those that failed (a Build warning). Spec added
   (131 in all).
   Checked by Robert 2026-12-11 10:51 (same schema, Detect run): the row shows "none", correct
   (the his_ tables only point to the originals). A case with keys (e.g. products Structure
   only) is not needed (Robert): a parent with copied children as Structure only is the DBA's
   deliberate choice; pgTestBuilder does its best and the NOT VALID keys are the documented
   result (Preview, Relationships tab, audit report; covered by the specs).
   Note 2026-12-11: the sandbox was reset; the stand-ins for Fyne, pgx, Ginkgo and Gomega were
   rebuilt and the stick sources compiled and all specs passed before the changes.

- **Reachability check on the Tables tab** (Robert 2026-12-11: "does it make sense to
   re-evaluate after a table has been marked as driving?"; for 1.4.2, approved and built)
   The suggestion depends only on the structure and does not change when a table becomes
   Driving. But whether a Follow table gets rows depends on the driving tables: today that is
   only seen after Calculate ("no rows selected: ... not reached from a driving table"), which
   takes minutes on a large schema. It can be worked out at once from the relationships alone,
   the same way the selection walks them:
   - rows start in the driving tables (and Full tables: all rows);
   - down: from a driving table or a table reached downward, into its Follow children (never
     from a Full parent, never into Full, Driving, Parent only, Structure only or Ignore);
   - up: from every table with rows to its parents (rows reached upward are not followed down,
     but their parents are);
   - after every class change and relationship change (no database needed).
   A Follow or Parent only table that is not reached gets a note in "Suggested because":
   "⚠ not reached from a driving table: will get 0 rows (Full, Driving, Structure only or
   Ignore?)"; the summary line counts them ("... · 7 not reached"). Example (shop schema,
   customers driving): audit_log and customer_notes (no foreign key) flagged; products not (a
   parent of order_lines).
   Built 2026-12-11 for 1.4.2 (`reach.go`, `ui_tables.go`, `ui.go`; Robert: "build it"), to
   test: Unreached() plans the selection (NewSelector, no database) and walks x.down from the
   driving tables, then x.up from every table with rows (incl. foreign keys that are not
   followed, virtual FKs); worked out again after every change (markDirty, new graph). Tables
   tab: the note leads "Suggested because"; the summary line under "Driving: ..." says "⚠ N
   Follow / Parent only tables not reached ... (filter "⚠ Not reached")"; the class filter has
   a new choice "⚠ Not reached" (then Set class for shown tables gives them a class at once).
   Nothing is said before a driving table is chosen. Specs: reach_test.go (7), 138 in all; a
   bug put in on purpose (no up pass) was caught.
   Tested by Robert 2026-12-11 on nibsec_his (customers 10%): 10 not reached, exactly the 10
   Follow tables with 0 rows in the Build of 10:46. The Class column was widened (115 → 150)
   so "Structure only" fits.

**Released: pgTestBuilder 1.4.1** (frozen 2026-11-27, `releases/pgTestBuilder/1.4.1/`, see
`RELEASE-1.4.1.md`; 1.4.0 unchanged in `releases/pgTestBuilder/1.4.0/`). Packages built by Robert
2026-11-27 and in the release folder, SHA256SUMS over all 5 files (checked); the Linux program
says "pgTestBuilder 1.4.1" (checked in the sandbox). Sources also in Robert's git. In it:
- **Table class "Parent only"** (built 2026-11-26, tested by Robert on Nibble mini (nibmini_lrg),
  seed 690339688, customers 10% driving: addresses Follow 35,937 rows (17.3%), customers 2,541,
  orders 4,046, invoices 3,641, shipments 2,882, the hint on addresses; addresses Parent only
  28,631 rows (13.8%), customers 1,753 (+753 owners of addresses that selected rows point to),
  orders 3,068, invoices 2,757, shipments 2,295, order_lines 9,204: the order chain exactly the
  ~10.2% of the driving customers; the approved design below; the hint "consider Parent only"
  now comes first in the notes of its table, so a narrow Notes column does not cut it off;
  tested by Robert 2026-11-27):
  class "parent" ("Parent only" in the window), between Follow and Ignore; the selection leaves
  out every "down" step into such a table (as for Full and Driving); its rows come only through
  "up" steps (rows selected via up are never followed down, so it pulls no children either).
  Preview notice "parent only, N rows as parents of selected rows; children not followed";
  Relationships tab: its foreign keys unticked and greyed with "not followed (parent only)",
  virtual FKs with that note; Tables summary counts it; audit report "parent only". No
  suggestion. The temporary source indexes skip it automatically (no "down" steps).
- **Where the rows come from** (built 2026-11-26, tested by Robert on Nibble mini (counts, hint on addresses); Robert's question "can we show
  WHAT others?"): the selection counts per relationship the rows each step adds (children of a
  parent, parents for a child). Preview notices: driving tables "10% chosen + 60 rows needed by
  other selected rows: addresses 32 · orders 28"; other tables with more than one source
  "children of: customers 300 · addresses 45", "parents for: ...". Hint on a Follow table that
  passes rows down into a table a driving table also reaches: "45 rows of orders came in through
  addresses, not through a driving table: consider "Parent only" for addresses". Tested in the
  sandbox (PostgreSQL 16, a mini schema like Nibble mini: 1,000 customers 10% driving, 2,000
  addresses, 3,000 orders with 20% to another customer's address): Follow 345 orders / 160
  customers with the hint; Parent only 300 orders / 135 customers ("needed by: addresses 35").
- **Smarter temporary source indexes** (built 2026-11-25; checked by Robert 2026-11-27 on nibsec_10m: 10% and 2% no proposal, 1% three proposals (sales_orders, purchase_order_lines, tickets), the seed hint with an empty Seed field; the gain with/without at 1% is open item 5; the design below): an
  index is only proposed when its "down" step reads less than 2% of the child table (share =
  selected rows of the parent / all its rows), from the last Calculate (the Preview result), else
  estimated from the classes; others are not listed. The window shows per index "reads ~0.4%"
  ("(estimate)" before the first Calculate) and "last Calculate: 14.2 s in these steps"; with an
  empty Seed field a line advises a fixed seed to compare. The command line estimates from the
  classes. Tested in the sandbox: the share (driving, full, follow, from a result), the step time
  from the result, the share text. To check on nibsec_10m: 10% (nothing proposed) and 0.1-1%.
  Design: **Smarter temporary source indexes** (approved by Robert 2026-11-25)
     The proposal now only looks at the size of the child table (> 10,000 rows). An index only helps
     when a "down" step looks up relatively few parent keys; with millions of keys PostgreSQL
     prefers a full scan with a hash join (nibsec_10m at 10%: customer_contacts -> sales_orders, 2M
     keys, 30M rows, index not used). Ideas: (a) base the proposal on the last Calculate (detailed
     log, or the Preview: keys per step against the table size); (b) show per index what it would
     have saved in the last Calculate ("~14 s"); (c) a short note in the window: "helps most with
     small selections". Also: remind to use a fixed seed when comparing runs.
     Design (Robert's choices 2026-11-25):
     - Rule: an index is only proposed when the "down" step reads a small share of the child table:
       share = selected rows of the parent / all rows of the parent; propose when the share is
       below **2%** (and the child table above 10,000 rows, as now). Not useful: **hidden** (not
       listed); when nothing is useful, no window.
     - Numbers: after a Calculate the Preview result (selected rows per table, exact); before the
       first Calculate an estimate from the classes (driving p% -> p%, full -> 100%, follow -> the
       highest driving percentage, the cautious choice).
     - Window: per index the share ("reads ~0.4%") and what it would have saved: the time of the
       "down" steps of that relationship in the last Calculate (steps of 1 s or more, from the
       selection result). Hint at "... without indexes" when the Seed field is empty: "To compare
       with and without indexes, fill in a fixed seed".
     - Command line: the same rule for --source-indexes create (and for the advice).
     - Test: nibsec_10m at 10% (nothing proposed) and at 0.1-1% (proposed and used).

  Design: **Table class "Parent only"** (approved by Robert 2026-11-26)
     A one-way street: the table only gets the rows that other selected rows point to (their
     parents, "up"); it never gets rows as children of selected rows ("down"). E.g. addresses: a
     selected customer brings its address, but the addresses never pull in all orders, invoices and
     shipments that use them.
     - Effect: every "down" step into the table is left out (as if Follow were unticked on all its
       foreign keys, real and virtual); its own parents still come along (the foreign keys hold).
     - Name: "Parent only" (Robert's term). Not suggested by pgTestBuilder for now: the DBA chooses
       it; later, when practice shows which tables get it, maybe a suggestion.
     - Tables tab: a class like the others, also in "Set class for shown tables...". Relationships
       tab: the foreign keys of such a table show "not followed (parent only)" and cannot be ticked
       there (change the class instead).
     - Preview: "added as children" stays empty; a notice per table, e.g. "addresses: parent only,
       12,000 rows as parents of selected rows; children not followed".
     - Profile and command line: saved like the other classes; run does the same. Audit report: the
       class "parent only" in the table list.

**Released: pgTestBuilder 1.4.0** (frozen 2026-11-25, `releases/pgTestBuilder/1.4.0/`, see
`RELEASE-1.4.0.md`). Packages built by Robert 2026-11-25 and in the release folder, SHA256SUMS
over all 5 files (checked); the Linux program says "pgTestBuilder 1.4.0" and lists
--source-indexes in its help (checked in the sandbox). Sources also in Robert's git.
Measured on nibsec_10m (10% driving, 2026-11-25): the 3 indexes (30M + 10M + 5M rows) took 34 s to
create but were not used: the "down" steps look up the children of millions of selected rows, so
PostgreSQL reads the table with a hash join (plan in the log). The two runs had different seeds
(111.7M vs 198.6M rows selected), so their times do not compare. See open item 4. Contents of
1.4.0:
- **About window** (built 2026-11-25, tested by Robert; as in QNibbler): menu Help → About
  pgTestBuilder (macOS menu bar; a menu row on Windows and Linux). Icon, name and version,
  "Nibble-IT – small, safe test databases from production data", the Nibbler animation
  (internal/nibbler/nibbler.go copied unchanged from QNibbler), "Coded with love by Robert de Laat
  – www.nibble-it.nl", and in small print: data folder (and why), masking policy (fingerprint),
  locales, audit reports, detailed logs (and this session's file), the source (product).
  build/package.sh now also leaves logs/ out of the fyne-cross copy. The source archive of 1.4.0
  must include internal/.
- **Temporary source indexes** (built 2026-11-25; tested by Robert on nibsecl: 1 index proposed,
  created, used by Calculate and Build, dropped after the Build; first a crash when the window
  opened (a checkbox ticked before it was in the list), fixed; the log analyser now lists the
  source indexes in its Overview (they are made before a run starts); buttons made clearer after
  Robert's question: [Cancel] [Copy SQL] [Calculate/Build without indexes] [Create N and
  calculate/build], Cancel stops the Calculate or Build. After Robert's question (compare with and
  without): the window comes every time and lists missing AND existing helpful indexes; a tick
  means "there for this run" (missing + ticked: created, existing + unticked: dropped; the main
  button says "Calculate: create 1, drop 1"); "... without indexes" drops ours; "Don't ask again in
  this session" keeps them as they are; button "Drop temporary indexes (N)" in the bottom bar,
  only shown while they exist (ours, and leftovers kept at connecting); "Don't ask again" is reset
  when the indexes are dropped (the button, after the Build, another source), tested by Robert
  apart from this reset; the question only comes when a helpful index is missing (all there, e.g.
  the Build after a Calculate that created them: no question, a Log line), after Robert found the
  question at Build unexpected; tested by Robert 2026-11-25 13:50 on nibsecl with the detailed
  log: index nibptb_sales_orders_contact_id_customer_id created (35 ms) at Calculate, Build without
  a question using it, dropped after the Build (44 ms); the analyser lists both; the approved design
  below).
  Only what helps pgTestBuilder's own run (Robert, 2026-11-25): the "down" steps of the selection
  look up child rows by their foreign-key columns; up-steps and the copy use primary or unique
  keys, which are indexed already. So proposals are only: the FK columns of a followed
  relationship (real or virtual) on a child table above 10,000 rows without a valid btree index
  starting with those columns (any order; partial and expression indexes do not count);
  partitioned tables are left out (CONCURRENTLY is not possible there). Window: before
  Calculate and Build, "Temporary indexes on the source (N)" with a checkbox per index (rows,
  relationships), [Run without] (not asked again in this session; the SQL goes to the Log as
  "Index advice"), [Copy SQL], [Create N and run]; a progress window with Cancel; not the owner
  or a standby: advice only. Dropped after the Build (done, failed or cancelled), when another
  source is chosen (on the old source) and at closing; on connecting, nibptb_ indexes this
  session did not make are listed with the question to drop them. Never copied (ddl_sql.go
  leaves nibptb_ out). Audit report: "Temporary source indexes" ({{source_indexes}}). Command
  line: --source-indexes advice (default, SQL in the run log) or create (dropped at the end of
  the run). Startup line 3 changed. Tested in the sandbox (PostgreSQL 16): the index query
  (expression column, partial index, ours), the owner check (not the owner: false), CREATE and
  DROP INDEX CONCURRENTLY with the nibptb_ name. Not tested here: the window, a real run.
  Design: **Temporary source indexes** (approved by Robert 2026-11-25)
   Goal: speed up the selection with indexes on the source, created only with the DBA's approval
   and dropped again. Whether the source may be changed is the DBA's decision: a login without the
   rights only gets advice (e.g. read-only on production; allowed on a production clone).
   - Finding: before the selection of a Calculate or Build, for every relationship the selection
     follows (real and virtual FKs) the child table needs an index starting with the FK columns.
     Only tables with more than 10,000 rows (statistics). An existing index that starts with those
     columns counts; `nibptb_` indexes never count as existing ones.
   - Question: a window lists them (table, columns, rows, which relationship), with a checkbox per
     index and the buttons "Run without", "Copy SQL" and "Create N and run". Text says they stay
     until the Build is done or pgTestBuilder closes.
   - Advice only (with the SQL) when the login may not create them (not the table owner) or the
     source is a standby (`pg_is_in_recovery()`).
   - Names: prefix `nibptb_`, e.g. `nibptb_orders_customer_id`. Created with CREATE INDEX
     CONCURRENTLY outside the snapshot transaction; an invalid index after a failure is dropped
     at once.
   - Lifetime (option B): kept during the session (later Calculates and the Build reuse them);
     dropped with DROP INDEX CONCURRENTLY after the Build (done or cancelled), when connecting to
     another source or schema, and when the program closes. After a crash the next connection
     finds `nibptb_%` indexes in the source schemas and asks to drop them. While they exist the
     Log says so.
   - Never copied to the target. Log: "Source changed temporarily: N indexes created (time) ...
     dropped"; the detailed log has the time per index; the audit report has a row "Temporary
     source indexes" (none, or the list with created and dropped).
   - Command line: advice only by default (in the run log); `--source-indexes create` creates
     them without asking (scheduled runs on a clone), dropped at the end of the run.
   - Startup line 3 becomes: "The source is only read, unless you approve temporary indexes;
     every Build runs in one transaction."

**Released: pgTestBuilder 1.3.0** (frozen 2026-11-25, `releases/pgTestBuilder/1.3.0/`, see
`RELEASE-1.3.0.md`). Packages built by Robert 2026-11-25 and in the release folder, SHA256SUMS
over all 5 files (checked); the Linux program says "pgTestBuilder 1.3.0" and its `analyse`
command wrote a report of a real log (checked in the sandbox). Sources also in Robert's git.
Known point: the plan of the copy (tables above 100,000 rows) not yet seen on a large schema.
 Contents of 1.3.0:
- **Detailed log switch next to Calculate** (2026-11-25, Robert's choice): the checkbox
  "Detailed log to file" moved from the Log tab to the bottom bar, before Calculate, Structure
  SQL and Build; the Log tab keeps the file path, "Open detailed log" and "Log analyser".
- **Fewer ANALYZEs of small key tables** (built 2026-11-25, tested by Robert on nibsecl: ANALYZE
  statements 240 -> 98 (42 target tables + ~28 key tables per selection), Calculate 6.26 s ->
  5.48 s, Build 15.24 s -> 14.22 s; "driving + full" 526 -> 153 ms, "orphans" 511 -> 176 ms): the two passes that
  analyze every key table skip those with fewer than 1,000 rows (and the empty ones); the
  "doubled" rule is unchanged. Expected on nibsecl: ~60-80 fewer ANALYZEs per selection.
- **Plan of the copy for large tables** (built 2026-11-25; not yet seen on a large schema): with the detailed log
  on, the copy of a table above 100,000 rows (statistics) first writes its plan (kind "plan",
  EXPLAIN in a savepoint on the source snapshot); the analyser's Tables tab shows the top node
  ("Hash Join", "Nested Loop", ...) as "Copy plan". Tested in the sandbox: the analyser with a
  plan line. To check on a large schema.
- **Log analyser** (built 2026-11-25, tested by Robert: window and Save report, report
  pgTestBuilder_20261125_1207_robert_analysis.md/.pdf; the approved design below). Built as
  designed: button "Log analyser" in the Log tab (this session's file, else a file chooser in
  logs/), and in the closing question ([Cancel] [Log analyser] [Keep the log file] [Close and
  delete]; the analyser stops the closing, close again afterwards); a window with the tabs
  Overview, Where the time went, Tables (sort, filter), SQL, Errors, Compare runs; "Save report"
  writes <log>_analysis.md and .pdf into logs/; `pgTestBuilder analyse <logfile>` writes them next
  to the log file. Extra: "(outside the phases)" shows the time not in a phase (connecting,
  reading the structure, masking setup, key tables). Compare works between runs of one file.
  Tested in the sandbox on Robert's two nibsecl logs of 2026-11-25 (overview, phases, tables,
  SQL kinds, compare build#1 23.3 s vs 14.8 s, the PDF). Not tested here: the window.
- **Fewer round trips** (built 2026-11-25, tested by Robert on nibsecl with the detailed log:
  Calculate 9.1 s -> 6.2 s, Build 23.3 s -> 14.8 s; 0 EXPLAINs (all tables below 100,000 rows),
  "keys, indexes, views" 7.2 s -> 3.0 s, structure 1.2 s -> 0.6 s, owners 1.1 s -> 0.4 s; no
  errors. Designs below, approved by Robert):
  EXPLAIN in advance only for selection steps that read a source table above 100,000 rows; a
  step of 5 s or more without one gets its plan afterwards, marked "plan made after the step"
  in the Log and the audit report. Every Build step is one call ("SAVEPOINT ptb_step; <statement>
  ; RELEASE SAVEPOINT ptb_step"); on an error ROLLBACK TO SAVEPOINT as before. Tested in the
  sandbox (PostgreSQL 16, one multi-statement query per step): a failing step rolls back to the
  savepoint and the transaction goes on; a trailing "--" comment is no problem. To check by
  Robert: the same nibsecl Calculate and Build with the detailed log, compared with
  calculate#1 9.1 s and build#1 23.3 s of 2026-11-25.
- **Detailed logging** (built 2026-11-25, tested by Robert, done: detailed log file made in the window
  with Detect, Calculate and Build, each with its "Where the time went"; fixed after his file:
  counting steps show no rows, no double "(N rows)", the window's result lines now carry the run
  label; the closing question (Keep the log file, Close and delete) and `run --log detailed`
  tested by Robert 2026-11-25; the approved design below). Built as
  designed, with: the Log lines and Detect runs also in the file (Detect gets its own "Where the
  time went"); the question at closing has [Cancel] [Keep the log file] [Close and delete] (the
  [Log analyser] button comes with that item); the SQL tracer is always attached but returns at
  once when the log is off; the Build key is never in a statement (COPY data, see setupMasking),
  so no redaction is needed. Tested in the sandbox: the file format, multi-line text, the tracer
  with an error (SQLSTATE, hint, position), savepoints left out, "Where the time went".
  Not tested here: the window (checkbox, button, closing question) and real pgx (typecheck
  against stubs only).
  Design (approved 2026-11-25):
   Goal: see exactly what the tool does and where the time goes, to debug and to find
   improvements. The Log tab stays as it is; the details go to a file.
   - Window: checkbox "Detailed log to file" in the Log tab, **off at every start**; button "Open
     detailed log" (opens the file in the default editor, or the logs folder when there is no
     file); the Log tab says where the file is.
   - Command line: `pgTestBuilder run ... --log detailed`; that file is **kept**, next to the run
     log in audit/.
   - File: `logs/` in the data folder, `pgTestBuilder_<yyyymmdd>_<hhmm>_<OS user>.log` (command
     line: `run_` in the name). The window **deletes its file when the program closes**, unless
     the user chooses "Keep the log file" (see item 5); after a crash the file stays (the user
     deletes it). Fixed line format (time, run, kind, object, duration, rows, text) so the log
     analyser (item 5) can read it.
   - Content: start information (version, OS, data folder, profile, policy fingerprint, locales,
     server product); every SQL statement on source and target via the pgx tracer (start, duration,
     rows, full error with SQLSTATE, detail, hint, position); the masking setup SQL in full once per
     Build; every copy step (table, start, end, rows, rows/s, bytes, progress every 10 s); every
     Build step (create table, primary key, each index, foreign key, check, view, comment, grant,
     analyze, owner) with its duration; every selection round (driving, down, orphans, up, counts)
     with rows and duration; Detect per table (time, columns, categories only); user actions
     (connect, Save, Calculate, Build, Cancel, class changes).
   - "Where the time went" at the end of every Calculate and Build: time and share per phase, the
     20 slowest steps, and the total per kind of step (copy, index, foreign key, analyze, ...).
   - Never in the file: data values, sampled values, passwords, the Build key (shown as ***),
     query parameter values.
   - Performance: lines go through a buffer and a separate writer goroutine (GUI and Build never
     wait for the disk); nothing per row; practically free when off.


  Design: **EXPLAIN only when useful** (found 2026-11-25 in Robert's detailed log;
   designed 2026-11-25)
   Before every selection statement the tool runs EXPLAIN (one round trip, ~6 ms on Robert's
   network) and keeps the plan only when the step takes 5 s or more. nibsecl: calculate#1 had 180
   EXPLAINs = 3.1 s of 9.1 s (34%), build#1 201 = 3.2 s of 23.3 s (14%); no step was slow, so
   every plan was thrown away. Options: (a) EXPLAIN only for steps on tables above a size (e.g.
   100,000 rows), (b) EXPLAIN afterwards, only for a slow step (the plan is then made after the
   key tables changed and may differ from the one that ran), (c) a combination.
   Chosen by Robert 2026-11-25: **(c)**. Design: EXPLAIN in advance only when the source table the
   step reads has more than 100,000 rows (statistics); a step of 5 s or more without an advance
   plan gets one afterwards, marked in the Log and the audit report as "plan made after the step
   (the key tables had changed; it may differ from the plan that ran)".

  Design: **One batch per Build step** (found 2026-11-25 in Robert's detailed log, to
   design)
   Every Build step runs as SAVEPOINT, statement, RELEASE: three round trips. nibsecl, phase
   "keys, indexes, views": 7.2 s, of which the steps themselves 3.4 s; ~250 steps x 2 extra round
   trips x ~6 ms = ~3 s of waiting (the savepoint lines are left out of the detailed log, so only
   the phase total shows it). Idea: send "SAVEPOINT ptb_step; <statement>; RELEASE SAVEPOINT
   ptb_step" in one call (simple protocol); on an error the transaction is aborted after the
   savepoint, so ROLLBACK TO SAVEPOINT still works as now. Check: statements that cannot be in a
   multi-statement string, the error position (relative to the whole string), the retry rounds.
   Expected gain here ~3 s; more on a server further away.

  Design: **Log analyser** (approved by Robert 2026-11-25)
   Goal: make a large detailed log usable: where the time went, what failed, before/after.
   - Line format of the detailed log: time, run (calculate#1, build#1), kind (sql, copy, index,
     fk, analyze, selection round, detect, action, ...), object, duration, rows, text; readable
     for a person, quick to read for the analyser (streamed, files of hundreds of MB).
   - At close, when detailed logging was used: "Detailed logging was used in this session
     (size, runs). The log file is deleted when pgTestBuilder closes." with [Close and delete]
     [Keep the log file] [Log analyser].
   - Button "Log analyser" in the Log tab at any time; it can also open another file (e.g. a log
     kept from the command line).
   - Window with tabs: Overview (session, runs with durations, errors and warnings); Where the
     time went per run (phases with share, 20 slowest steps, totals per kind); Tables (per table
     selection time, copy time, rows, rows/s, index time; sortable, filter); SQL (statements
     grouped by type: count, total, average, max); Errors (every error and warning with its step);
     Compare runs (two runs side by side per phase and per table, with the difference).
   - "Save report": the analysis as .md and .pdf in logs/, in the style of the audit report; it
     stays after the raw log is deleted.
   - Command line: `pgTestBuilder analyse <logfile>` writes the same report.

  Background of the two items above:
  4. **Fewer ANALYZEs of small key tables** (found 2026-11-25 in Robert's log analysis, to design)
     nibsecl, one Detect + Calculate + Build: 240 ANALYZE statements, 2.9 s = 15% of all SQL time.
     42 are the target tables after the copy; ~200 are the temporary key tables of the selection,
     ~100 per selection (Calculate and Build each run one). Per selection: two passes that analyze
     every key table (after "driving + full" and before "up": 2 x 42 = 84, also empty and tiny
     ones), plus a key table that at least doubled (only when it grew by 1,000 rows or more). The
     copy itself does no extra ANALYZE: it joins each source table with its key table using the
     last statistics (at most a factor 2 off). Idea: in the two passes skip key tables below a
     size (e.g. 1,000 rows, and always the empty ones); check that the plans of the later steps
     stay good (the detailed log and the analyser show it).

  6. **Plan of the copy for large tables in the detailed log** (idea 2026-11-25, to test on a large
     schema)
     Question: would an extra ANALYZE of the key tables before the copy help? Probably not: every key
     table is analyzed during the selection (last before "up", and again when it doubled), so its
     estimate is at most a factor 2 off when the copy starts, and the copy (source table JOIN key
     table) only switches between "look up each key via the primary key" and "read the whole table"
     at a much larger error. Cost of an extra pass: ~42 round trips (~0.5 s on Robert's network).
     It could matter on a very large source near that tipping point. To find out: with the
     detailed log on, write the EXPLAIN of the copy statement for tables above 100,000 rows (one
     extra round trip per large table) and compare rows/s per table in the analyser. Only when a
     wrong plan shows up: ANALYZE those key tables before their copy.

**Released: pgTestBuilder 1.2.1** (frozen 2026-11-23, `releases/pgTestBuilder/1.2.1/`, see
`RELEASE-1.2.1.md`). Packages built by Robert 2026-11-23 and in the release folder, SHA256SUMS
over all 5 files (checked); the Linux program says "pgTestBuilder 1.2.1" (checked in the sandbox).
Known point: the fork warning is tested on the real version() text of Robert's EDB server, not
yet in the app against an EDB server (no EDB server at hand). Changes after the freeze go into
1.2.2 or 1.3.0. Contents of 1.2.1:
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
- **Startup lines in the Log** (built 2026-11-23, tested by Robert): the window's Log starts with
  "pgTestBuilder <version> — small, safe test databases from production data", "Maintained with
  love by Nibble IT | Postgres Professionals" and "The source is only read; every Build runs in
  one transaction.", before the Data folder line.
- **Easter egg** (built 2026-11-23, tested by Robert: works): type "nibble" in the filter of the Tables
  tab. A window shows the byte 0100 1110 ('N' for Nibble) whose low nibble is eaten bit by bit,
  credits, and numbers counted from the audit folder (Builds, first Build, rows copied, columns
  masked, sensitive columns left unmasked). Only in the window; reads only the audit .json files;
  closing it clears the filter. Not documented on purpose (only in this TODO).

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

- Detecting personnel numbers and similar codes (employee_number, employee_code) automatically,
  discussed 2026-12-11: they stay as they are unless the DBA gives them a rule (e.g. Type4Type,
  one-to-one on a UNIQUE column); the DBA is responsible for choosing wisely.

- Extra resets on the Tables tab ("Reset shown tables to suggestion", "Back to saved"), discussed
  2026-12-11 after Robert set many tables to Ignore by mistake: *Reset to suggestion* (Profile
  row: all table classes and percentages back to the tool's suggestion, not the saved profile)
  is enough; to go back to the last Save, close without saving and open again.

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
