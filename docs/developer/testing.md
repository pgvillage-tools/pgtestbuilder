# Testing


The tests use [Ginkgo](https://onsi.github.io/ginkgo/) with the Gomega matchers (`go.mod`:
Ginkgo v2.35.0, Gomega v1.44.0, as in pgdemo and QNibbler). 258 specs in 3 suites; they need no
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
| `targetguard_test.go` | the safety of the target: identity (same after a restart, fail safe when unknown, another database noticed), the production label, the role check per PostgreSQL version, one lock per target schema in sorted order, the Build transaction (lock, check again, then drop; nothing dropped when the check fails; the messages for a held lock and a busy schema), objects in other schemas (new since the confirmation, the message, the audit line, the Structure SQL comment), targets.json, own file names for two runs in the same second |
| `release_test.go` | the release check (rules, Keep reason, policy change, tables without rows, Detect warning, audit line), strict privacy mode (decisions for every column, Detect missing or out of date, partial masking, possibly sensitive), the full-replacement defaults, partial masking, the JSON allowlist SQL, Set method with a reason and only new columns, the random sample |
| `policydiff_test.go` | the policy change check sees JSON without and with an allowlist as different methods |
| `safefile_test.go` | safe file names (slashes, backslashes, `..`, a leading dot, long and Windows reserved names), staying inside the folder, no writing through a symbolic link, the new file rights |
| `logfilter_test.go` | no data values in the logs: Detail and Where left out, class 22 values replaced (also inside JSON), other messages unchanged, copied bodies shortened, the analysis report, the diagnostic log (0600, warning line, unfiltered) |
| `classify_rows_test.go` | tables without rows (Ignore, Structure only) the same in the window and on the command line, no release-check problem |
| `sec004_test.go` | who saved the profile last, and the warning for a profile writable by everyone |
| `connsec_test.go` | SSL: the default per host, the warning per mode, the certificate files in the connection URL, the text for the checks and the audit report |
| `superuser_test.go` | the superuser warning, the Logins row of the audit report, the example script with minimal rights (one server, a separate target server, default target names) |
| `sqllex_test.go` | the SQL lexer (literals, `E''` escapes, nested dollar quotes, nested comments, quoted names, lines), the schema rewriting (identifiers yes, literals and comments no, search_path, regnamespace, quoted and reserved names), the leftover check and dynamic SQL |
| `manual_test.go` | the user manual in the program: every page of the nav there, no broken link or heading in the docs, readable pages, the cache folder per version |
| `internal/nibbler/*_test.go` | the About animation (as in QNibbler) |
| `internal/mdhtml/*_test.go` | Markdown to HTML for the user manual: heading ids as MkDocs makes them, nested lists, note boxes, tables, code, links between pages, images; reading the nav of `mkdocs.yml`; the pages with their navigation; the link check |

The masked values themselves are made by SQL functions in the target database; specs for those
(and for the selection and Build against a real PostgreSQL) are planned (TODO.md).

The CI runs `go vet ./...` and `go test ./...` on every pull request (job *test* in
`.github/workflows/ci-run-on-pr.yaml`).
