# Building

## Requirements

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

Each package has a `docs` folder (README, the masking design as `MASKING.md`, the command line page as `COMMAND_LINE.md`, the template example and `FIRST_START.txt`).
The logo and report template of the build folder (`audit/logo.png`, `audit/template.md`) are
included too (folder `audit_default`; in the Mac app under `Contents/Resources`). The first time
a report is written, pgTestBuilder copies them to its audit folder when that folder has none of
its own; a marker file (`.pgtb_defaults_copied`) makes sure this happens once, so a logo or
template that is changed or removed there is never overwritten. Delete the marker to get the
package's versions of missing files again.
The apps are not signed: macOS asks once for *Open Anyway* (System Settings > Privacy & Security),
Windows shows *More info > Run anyway*. Profiles, policies, locales and audit reports are kept in
the shared data folder of the computer (see [Data folder](../usage/profiles.md#data-folder)).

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
| `manual.go` | The user manual: `docs/` and `mkdocs.yml` built into the program, written as HTML pages and opened from the Help menu |
| `internal/mdhtml` | Markdown to HTML pages with the navigation of the site (from QNibbler's mdhtml, extended), and the link check of `docs/` |

## Documentation site

This site is built with [Material for MkDocs](https://squidfunk.github.io/mkdocs-material/) from
`docs/` and `mkdocs.yml`; the packages it needs are in `docs-requirements.txt`.

```bash
python3 -m venv .venv && . .venv/bin/activate
pip install -r docs-requirements.txt
mkdocs serve            # http://127.0.0.1:8000, reloads on every change
mkdocs build --strict   # as the CI does: every warning is an error
```

The same pages are built into the program as the user manual (*Help → User manual*, `manual.go`):
a change in `docs/` or in the nav of `mkdocs.yml` ships with the next build, and `go test` fails on
a page missing from the nav or a broken link or heading.

Every pull request runs `mkdocs build --strict` (job *docs* in `.github/workflows/ci-run-on-pr.yaml`).
Every published release deploys the site with `mike` to the `gh-pages` branch, as version
`<major>.<minor>.x` with the alias `latest` (`.github/workflows/build-and-publish-docs.yaml`).
