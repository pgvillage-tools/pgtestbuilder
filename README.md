# pgTestBuilder

Desktop tool (Go + Fyne) for PostgreSQL DBAs that copies a **referentially sane subset** of a
PostgreSQL schema into a new schema, for building test databases: a percentage of the driving
tables plus every row they need, the whole structure of the source, and the personal data masked
on the way, with an audit report for every Build.

**Documentation: <https://pgvillage.github.io/pgTestBuilder>** (installation, using the window,
masking, the command line, profiles, design, building and testing, releases).

The same pages are in [`docs/`](docs/index.md) and built into the program (*Help › User manual*); every package has the README, the masking design
and the command line page in its `docs` folder.

## Quick start (from source)

Needs Go 1.25 or newer and a C compiler (Fyne uses cgo; on a Mac `xcode-select --install`), and
PostgreSQL 15 or newer for source and target.

```bash
go run .                       # start the window
go test ./...                  # the Ginkgo specs (no database, no screen)
bash build/package.sh          # packages for macOS, Windows and Linux in dist/
pgTestBuilder run --profile <file> --target <schemas>   # run a saved profile without the window
```

## Documentation site

```bash
pip install -r docs-requirements.txt
mkdocs serve                   # http://127.0.0.1:8000
mkdocs build --strict          # as the CI does
```

The site is published per release to the `gh-pages` branch with `mike`
(`.github/workflows/build-and-publish-docs.yaml`). Open work: `TODO.md`.

Copyright © 2025–2026 Nibble-IT
