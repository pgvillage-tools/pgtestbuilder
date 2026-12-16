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
- `--source-indexes create` (1.4.0): creates the temporary source indexes that would speed up the
  selection (only on tables the login owns) and drops them at the end of the run; without it
  (`advice`) they are only listed in the run log, with their SQL.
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
- sensitive-looking columns have no masking rule (release check not 0);
- the masking policy changed since the profile was saved, or the profile does not record its
  policy yet (in both cases: open the profile in the window, check the rules and save it);
- `--target` differs from the profile, a target schema is a source schema, or another Build into
  the same target schemas is running (GUI or command line).

A failed or interrupted run (Ctrl-C, `kill`) rolls back: the old test schema stays as it was.
Content detection is not run by `run`; it uses the results saved in the profile.

**Exit codes**

| Code | Meaning |
|------|---------|
| 0 | done |
| 1 | the Build failed or was stopped; rolled back, the target is unchanged |
| 2 | sensitive-looking columns without masking; nothing was written |
| 3 | the masking policy changed since the profile was saved; nothing was written |
| 4 | arguments, profile, password file, connection or target check; nothing was written |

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
