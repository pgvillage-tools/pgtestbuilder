# Installation

pgTestBuilder is a single program with no installer of its own. Download the package for your
system from the release, unpack it and start it.

## Packages

The packages land in `dist/`; the version shows in the window title and in the audit reports.
Targets that cannot be built on this machine are skipped, with the reason in the summary.

| Package | Contents | Needs (on a Mac) |
|---------|----------|------------------|
| `pgTestBuilder-<v>-macos-universal.zip` | `pgTestBuilder.app` for Apple silicon and Intel, macOS 11+ | Xcode command line tools |
| `pgTestBuilder-<v>-windows-amd64.zip` | `pgTestBuilder.exe` (no console window) | `brew install mingw-w64` (or Docker/Podman with fyne-cross) |
| `pgTestBuilder-<v>-linux-amd64.tar.xz` | binary, icon, desktop entry, `install.sh` | Docker/Podman with fyne-cross; or run the script on Linux x86_64 with `gcc libgl1-mesa-dev xorg-dev` |

Each package has a `docs` folder (README, the masking design, the command line page, the template example and `FIRST_START.txt`).
The logo and report template of the build folder (`audit/logo.png`, `audit/template.md`) are
included too (folder `audit_default`; in the Mac app under `Contents/Resources`). The first time
a report is written, pgTestBuilder copies them to its audit folder when that folder has none of
its own; a marker file (`.pgtb_defaults_copied`) makes sure this happens once, so a logo or
template that is changed or removed there is never overwritten. Delete the marker to get the
package's versions of missing files again.
The apps are not signed: macOS asks once for *Open Anyway* (System Settings > Privacy & Security),
Windows shows *More info > Run anyway*. Profiles, policies, locales and audit reports are kept in
the shared data folder of the computer (see [Data folder](usage/profiles.md#data-folder)).

## Linux

`sudo ./install.sh` from the unpacked folder installs in `/usr/local` and creates the shared
data folder `/var/lib/pgTestBuilder`; without sudo it installs in `~/.local` for one user.
See [Data folder](usage/profiles.md#data-folder) for the rights.

## PostgreSQL

PostgreSQL 15 or newer for source and target (1.2.0; until 1.1.0: 18 or newer). The target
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

## First start

Start pgTestBuilder and log in to the source database and schema. The window is described in
[Using the window](usage/gui.md); running a saved profile without the window in
[Command line](usage/cli.md).
