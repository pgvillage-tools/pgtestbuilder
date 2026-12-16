# Testing


The tests use [Ginkgo](https://onsi.github.io/ginkgo/) with the Gomega matchers (`go.mod`:
Ginkgo v2.35.0, Gomega v1.44.0, as in pgdemo and QNibbler). 175 specs in 3 suites; they need no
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
| `manual_test.go` | the user manual in the program: every page of the nav there, no broken link or heading in the docs, readable pages, the cache folder per version |
| `internal/nibbler/*_test.go` | the About animation (as in QNibbler) |
| `internal/mdhtml/*_test.go` | Markdown to HTML for the user manual: heading ids as MkDocs makes them, nested lists, note boxes, tables, code, links between pages, images; reading the nav of `mkdocs.yml`; the pages with their navigation; the link check |

The masked values themselves are made by SQL functions in the target database; specs for those
(and for the selection and Build against a real PostgreSQL) are planned (TODO.md).

The CI runs `go vet ./...` and `go test ./...` on every pull request (job *test* in
`.github/workflows/ci-run-on-pr.yaml`).
