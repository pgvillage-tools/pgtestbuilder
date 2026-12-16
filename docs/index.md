# pgTestBuilder

pgTestBuilder is a desktop tool (Go + Fyne) for PostgreSQL DBAs. It copies a **referentially
sane subset** of a PostgreSQL schema into a new schema, for building test databases: a
percentage of one or more *driving* tables, plus every row those rows need, with the whole
structure of the source and, where needed, the personal data masked on the way.

![pgTestBuilder](assets/logo.png){ width="96" align=right }

- **Select**: classify the tables (Full, Driving, Follow, Parent only, Structure only, Ignore),
  follow real and virtual foreign keys, and see per table what a run will copy before it runs.
- **Build**: rebuild the target schema with every object of the source (types, functions,
  sequences, tables, keys, indexes, views, triggers, row level security, grants) and copy the
  selected rows, all in one transaction.
- **Mask**: detect sensitive columns by name and by content, choose a method per column, and
  mask while copying, so unmasked values never leave the source server. Every Build writes an
  audit report.
- **Repeat**: save the choices in a profile and run it again from the window or from the
  [command line](usage/cli.md), e.g. every night.

!!! note "The tool suggests, the DBA decides"
    pgTestBuilder proposes classes, relationships, masking rules and indexes. Nothing is applied
    without your choice, and you stay responsible for choosing wisely.

## Where to start

| You want to | Read |
|---|---|
| install pgTestBuilder | [Installation](installation.md) |
| build a first test schema | [Using the window](usage/gui.md) |
| mask personal data | [Masking](usage/masking.md) |
| run a saved profile from cron or the Task Scheduler | [Command line](usage/cli.md) |
| know where profiles, policies and reports are kept | [Profiles and the data folder](usage/profiles.md) |
| understand how the selection works | [Design](design/overview.md) |
| build or test pgTestBuilder yourself | [Building](developer/building.md), [Testing](developer/testing.md) |
| see what changed | [Releases](releases.md) |

pgTestBuilder needs PostgreSQL 15 or newer for source and target, and runs on macOS, Windows
and Linux.
