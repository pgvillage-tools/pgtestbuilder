# Profiles and the data folder

## Profiles


Saved in `profiles/` in the [data folder](#data-folder).
File name: `host_port_database_schema.json`; for several schemas the names are joined with `+`
after their common prefix (`host_port_database_nibent_core+fleet+hr.json`).
Profiles are loaded automatically when you connect to a source and saved with *Save*;
passwords are never saved. A saved profile can be run without the window: see
[Command line](cli.md).

## Data folder

Profiles, the masking policy, locales and audit reports belong to the installation, not to one
user: every user of pgTestBuilder on a computer works with the same `profiles/`, `policies/`,
`locales/` and `audit/` (profiles never contain passwords; each user keeps his own `.pgpass`).
They are in one shared data folder per computer:

| System | Data folder |
|---|---|
| macOS | `/Users/Shared/pgTestBuilder` |
| Windows | `C:\ProgramData\pgTestBuilder` (`%ProgramData%`; a hidden folder in Explorer) |
| Linux | `/var/lib/pgTestBuilder` |

- The program creates the folder where the system allows it (macOS, Windows).
- **Linux: `sudo ./install.sh`** installs in `/usr/local` and creates `/var/lib/pgTestBuilder`.
  The user who runs sudo becomes the owner and **his primary group the group** of the data
  folder and of pgTestBuilder's files in `/usr/local` (mode 2775 with setgid, so new files get
  that group; with `setfacl` also a default ACL). Every member of that group (e.g. the PostgreSQL
  admins) can then use and change the shared profiles, policy, locales and reports; add users
  with `usermod -aG <group> <user>`. An existing folder is left as it is. Without sudo,
  `install.sh` installs in `~/.local` for one user, without a shared folder.
- **Write access is otherwise up to the customer**: the program never changes the rights of
  existing files. In the shared folder it creates folders as 775 and files as 664 and uses
  umask 002 for itself (Linux, macOS), so its own new files stay group-writable whatever the
  login umask. Files created by hand follow the user's umask (use 002, or the ACL above). On
  Windows, give the users *Modify* on `C:\ProgramData\pgTestBuilder` (by default a file made by
  one user can only be read by the others).
- When the shared folder cannot be used (Linux without the folder, no write access), the folder
  `pgTestBuilder` in the user's home folder is used, and the Log says why and what to do.
- **Development and USB stick**: started from a folder that already has `profiles/` or
  `policies/` (e.g. `cd /Volumes/ClaudeData/pgTestBuilder && ./pgTestBuilder`), that folder is
  used, as before 1.2.0. Older installations that kept their data in `~/pgTestBuilder` get a hint
  in the Log to move it to the shared folder.
- The Log starts with `Data folder: … (why); OS user …`; the **Data folder** button (profile
  bar) opens it. There is no button to switch to another folder.
- **Two users, one profile**: when you save a profile that someone else saved after you loaded
  it, pgTestBuilder asks before overwriting it (No: nothing is saved).
- The audit report says who ran the Build (`Run by: <OS user>`, `{{os_user}}` in a template);
  the Build log and the command-line log too.
- The command line uses the folder of the profile it runs (`--profile`), as before.
