# Command line


Profiles are made and changed in the window only. On the command line a saved profile is run,
for example from cron or the Task Scheduler. `run` does exactly what Build does in the window,
with the profile as it was saved: the same selection, masking rules, seed, target and audit report.

```bash
pgTestBuilder run --profile /var/lib/pgTestBuilder/profiles/10.0.0.3_5432_nibble_nibble_core+fleet+hr.json \
                  --target ni_nibble_core,ni_nibble_fleet,ni_nibble_hr
```

- `--profile`: the profile file. Its folder sits next to `policies/` and `audit/`: the policy is
  read from there, and the audit report and a log of the run (`..._run.log`) are written there.
- `--log detailed` (1.3.0): also writes the detailed log (see [the Log tab](gui.md)) next to the run log, as
  `..._run_detailed.log`; it is kept. `pgTestBuilder analyse <log file>` writes its analysis
  (`<log>_analysis.md` and `.pdf`) next to it.
- `--log diagnostic` (1.5.0): instead of the detailed log, a diagnostic log
  `..._run_DIAGNOSTIC.log`, readable only by the user who runs it (0600), with everything,
  also the error details (Detail, Where) and the full SQL of copied functions, views and triggers:
  these **can contain data values**. Only to find a problem; do not share the file. The run log
  and the audit report say that diagnostic logging was on, and where the file is.
- A run warns in its log when the profile or the policy can be changed by users outside the
  DBA group (writable by everyone, or group-writable for another group than the data folder's),
  and says who saved the profile last (1.5.0).
- A superuser login gives a ⚠ line in the run log and the audit report (row *Logins*), without
  stopping the run (the profile is the DBA's saved decision; 1.5.0).
- Connections use the profile's SSL settings; a connection to a network host that does not
  verify the server (sslmode other than verify-full) gives a ⚠ line in the run log and the audit
  report, without stopping the run (the DBA's saved choice; 1.5.0).
- `--source-indexes create` (1.4.0): creates the temporary source indexes that would speed up the
  selection (only on tables the login owns) and drops them at the end of the run; without it
  (`advice`) they are only listed in the run log, with their SQL.
- `--drop-dependents` (1.5.0): objects in other schemas that depend on the target (views,
  foreign keys, column defaults, ...) are dropped with it by `DROP SCHEMA ... CASCADE`; without it
  the run stops with exit code 5 and lists them. The run log and the audit report record it.
- `--target`: required, as a check. It must be exactly the target schema(s) saved in the profile
  (all of them, separated by commas, in any order); otherwise nothing is done.
- The profile must have a target (check it with *Target...* in the window and save the profile).
- Passwords: only from the PostgreSQL password file, the same file psql and pg_dump use. Its
  location is `PGPASSFILE`, or else `~/.pgpass` (Mac, Linux) or
  `%APPDATA%\postgresql\pgpass.conf` (Windows). There is one line per connection,
  `host:port:database:user:password`, and `*` matches anything. On Mac and Linux the file must
  be private (`chmod 600`). Lines starting with `#` are comments, which you can use as labels:

  ```
  # pgTestBuilder source
  10.0.0.3:5432:nibble:postgres:secret1
  # pgTestBuilder target
  192.168.178.140:5432:nibble:postgres:secret2
  ```

  When the target is the same database as the source, with the same login, one line serves both.
  If a line is missing, run names the connection it needs.

**Safety.** `run` stops before anything is written when:
- the release check finds masking problems (the same check as in the window, see
  [Masking](masking.md)): sensitive-looking columns without a working rule, *Keep* without a
  reason, and in strict privacy mode more;
- the masking policy changed since the profile was saved, or the profile does not record its
  policy yet (in both cases: open the profile in the window, check the rules and save it);
- `--target` differs from the profile, a target schema is a source schema, or another Build into
  any of the same target schemas is running (GUI or command line);
- the target database is labelled `production` (`pgtestbuilder.environment`), or `targets.json`
  exists and does not list the target;
- objects in other schemas depend on the target and `--drop-dependents` is not given (exit code 5).

Inside the Build transaction, before anything is dropped, the target and the source are checked
again on the Build's own connections (the same cluster and database as checked, see
[Using the window](gui.md)); any difference stops the run with nothing changed.

A failed or interrupted run (Ctrl-C, `kill`) rolls back: the old test schema stays as it was.
Content detection is not run by `run`; it uses the results saved in the profile.

**Exit codes**

| Code | Meaning |
|------|---------|
| 0 | done |
| 1 | the Build failed or was stopped; rolled back, the target is unchanged |
| 2 | the release check found masking problems (sensitive-looking columns without a working rule, Keep without a reason; in strict privacy mode also Detect missing or out of date, columns without a decision, partial masking without a reason); nothing was written |
| 3 | the masking policy changed since the profile was saved; nothing was written |
| 4 | arguments, profile, password file, connection or target check; nothing was written |
| 5 | objects in other schemas depend on the target (no `--drop-dependents`); nothing was written |

**Where the program is.** Mac: `/Applications/pgTestBuilder.app/Contents/MacOS/pgTestBuilder`;
Linux (`install.sh`): `~/.local/bin/pgTestBuilder` or `/usr/local/bin/pgTestBuilder`; Windows:
`pgTestBuilder.exe` in the unzipped folder. On Windows the output appears in a command prompt.
Under the Task Scheduler there is no console, so check the log file and the exit code there.
`pgTestBuilder help` lists the options and `pgTestBuilder version` shows the version.

**Scheduling examples** (every working day at 06:30):

- cron (Linux, Mac), `crontab -e`:
  ```
  30 6 * * 1-5  /usr/local/bin/pgTestBuilder run --profile /var/lib/pgTestBuilder/profiles/x.json --target ni_nibble_core,ni_nibble_fleet,ni_nibble_hr >/dev/null 2>&1
  ```
- systemd timer (Linux): `~/.config/systemd/user/pgtb-nibble.service`
  ```
  [Service]
  Type=oneshot
  ExecStart=%h/.local/bin/pgTestBuilder run --profile %h/pgTestBuilder/profiles/x.json --target ni_nibble_core,ni_nibble_fleet,ni_nibble_hr
  ```
  and `pgtb-nibble.timer`
  ```
  [Timer]
  OnCalendar=Mon..Fri 06:30
  Persistent=true
  [Install]
  WantedBy=timers.target
  ```
  then `systemctl --user enable --now pgtb-nibble.timer`. A failed run shows in
  `systemctl --user status pgtb-nibble`.
- launchd (Mac): `~/Library/LaunchAgents/nl.nibble-it.pgtb-nibble.plist` with `ProgramArguments`
  = the program path, `run`, `--profile`, the file, `--target`, the schemas, and a
  `StartCalendarInterval` (Hour 6, Minute 30, Weekday 1-5); load it with
  `launchctl load ~/Library/LaunchAgents/nl.nibble-it.pgtb-nibble.plist`.
- Task Scheduler (Windows): *Create Basic Task*, action *Start a program*: `pgTestBuilder.exe`
  with the arguments `run --profile C:\Users\robert\pgTestBuilder\profiles\x.json --target ...`.
  Run it under the user whose `%APPDATA%\postgresql\pgpass.conf` has the passwords.
