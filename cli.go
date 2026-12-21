package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Command line: run a saved profile without the GUI, for example from cron.
//
//	pgTestBuilder run --profile <profile.json> --target <schema[,schema...]>
//
// Profiles are made and changed in the GUI only; run does exactly what Build
// does there, with the profile as it was saved. Passwords come from the
// PostgreSQL password file (.pgpass). See docs/usage/cli.md.

// Exit codes of run.
const (
	exitOK        = 0
	exitFailed    = 1 // the Build failed or was stopped; rolled back, the target is unchanged
	exitUnmasked  = 2 // the release check found masking problems (columns without a working rule, ...): nothing was written
	exitPolicy    = 3 // the masking policy changed since the profile was saved: nothing was written
	exitSetupFail = 4 // arguments, profile, password file, connection or target check: nothing was written
	exitExternal  = 5 // objects in other schemas would be dropped (no --drop-dependents): nothing was written
)

// isCommandLine: the program was started with a command (run, help, version).
func isCommandLine(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "run", "analyse", "analyze", "help", "-h", "-help", "--help", "version", "--version":
		return true
	}
	return false
}

// runCommandLine handles the command line and returns the exit code.
func runCommandLine(args []string) int {
	attachConsole()
	switch args[0] {
	case "version", "--version":
		fmt.Println("pgTestBuilder " + version)
		return exitOK
	case "run":
		return runProfile(args[1:])
	case "analyse", "analyze":
		return runAnalyse(args[1:])
	}
	fmt.Print(cliUsage)
	return exitOK
}

const cliUsage = `pgTestBuilder - subset copies of PostgreSQL schemas, with masking

Without arguments the program opens its window. On the command line it runs a
profile that was made and saved in the window:

  pgTestBuilder run --profile <profile.json> --target <schema[,schema...]> [--log detailed]
                    [--source-indexes create] [--drop-dependents]

  --profile  the profile file (profiles/<host>_<port>_<database>_<schema>.json)
  --target   the target schema(s) of the profile, as a check: all of them,
             separated by commas, in any order; the run only starts when they
             are exactly the target schemas saved in the profile
  --log      detailed: also write a detailed log (every SQL statement and
             step with its duration, "Where the time went" at the end) next
             to the run log, as <...>_run_detailed.log; it is kept
  --source-indexes
             advice (default): indexes on the source that would speed up the
             selection are only listed in the log, with their SQL; create:
             they are created (CREATE INDEX CONCURRENTLY, only on tables the
             login owns) and dropped again at the end of the run
  --drop-dependents
             objects in other schemas that depend on the target (views,
             foreign keys, defaults, ...) are dropped with it by DROP SCHEMA
             ... CASCADE; without this the run stops (exit code 5) and lists
             them. Recorded in the run log and the audit report.

A target is checked again inside the Build transaction before anything is
dropped: the same cluster and database as checked, not a source schema, not a
database labelled production (ALTER DATABASE ... SET pgtestbuilder.environment
= 'production'), registered in targets.json when that file exists next to the
profiles folder, and no new objects in other schemas.

Passwords come from the PostgreSQL password file: PGPASSFILE, else ~/.pgpass
(Mac, Linux; chmod 600) or %APPDATA%\postgresql\pgpass.conf (Windows), one line
per connection: host:port:database:user:password

The policy is read from policies/ and the audit report and the log of the run
are written to audit/, both next to the profiles folder.

Exit codes:
  0  done
  1  the Build failed or was stopped; rolled back, the target is unchanged
  2  the release check found masking problems (sensitive-looking columns without a
     working rule, Keep without a reason; in strict privacy mode also: Detect not
     run or out of date, columns without a decision, partial masking without a
     reason); nothing was written
  3  the masking policy changed since the profile was saved; nothing was written
  4  arguments, profile, password file, connection or target check; nothing was written
  5  objects in other schemas depend on the target (no --drop-dependents); nothing was written

  pgTestBuilder analyse <detailed log file>
             writes the log analysis (where the time went per run, per table,
             per kind of SQL statement, errors, the last two runs compared) as
             <log name>_analysis.md and .pdf next to the log file

  pgTestBuilder version   shows the version
`

// cliSourceIndexes: the temporary source indexes of a run. With create they are
// made now; drop (always safe to call) removes them again at the end.
func cliSourceIndexes(ctx context.Context, log *cliLog, src ConnSettings, cat *Catalog, x *Selector, create bool) ([]*SourceIndex, func()) {
	none := func() {}
	rep, err := runBackend.srcIndexes(ctx, src, cat, x)
	if err != nil {
		log.say("Temporary source indexes: the check failed (%v); running without", err)
		return nil, none
	}
	exists := map[string]bool{}
	if len(rep.Leftovers) > 0 {
		for _, s := range rep.Leftovers {
			exists[s.Schema+"."+s.Name] = true
		}
		log.say("Temporary source indexes on the source that this run did not create (a run that did not finish, or one still going): "+
			"left in place; to drop them:\n%s", dropList(rep.Leftovers))
	}
	var todo, advice []*SourceIndex
	for _, p := range rep.Proposals {
		switch {
		case exists[p.Schema+"."+p.Name]:
		case create && p.CanMake && !rep.Standby:
			todo = append(todo, p)
		default:
			advice = append(advice, p)
		}
	}
	if len(advice) > 0 {
		why := "create them with --source-indexes create, or yourself"
		switch {
		case rep.Standby:
			why = "the source is a standby: create them on the primary"
		case create:
			why = "the login is not the owner of these tables"
		}
		log.say("Index advice: %d temporary index(es) would speed up the selection (%s):\n%s", len(advice), why, SourceIndexSQL(advice))
	}
	if len(todo) == 0 {
		return nil, none
	}
	t0 := time.Now()
	created, err := CreateSourceIndexes(ctx, src, todo, func(i int, s *SourceIndex) {
		log.say("Creating temporary source index %d/%d: %s on %s (%s rows)", i+1, len(todo), s.Name, s.Label(), fmtCount(s.Rows))
	})
	if err != nil {
		log.say("Temporary source indexes: %v; the run goes on with the ones created so far", err)
	}
	if len(created) == 0 {
		return nil, none
	}
	log.say("Source changed temporarily: %d index(es) created in %s; they are dropped at the end of the run",
		len(created), time.Since(t0).Round(100*time.Millisecond))
	return created, func() {
		t1 := time.Now()
		if err := DropSourceIndexes(src, created); err != nil {
			log.say("Temporary source indexes: dropping failed (%v); drop them yourself:\n%s", err, dropList(created))
			return
		}
		log.say("Source restored: %d temporary index(es) dropped in %s", len(created), time.Since(t1).Round(100*time.Millisecond))
	}
}

// runAnalyse: pgTestBuilder analyse <logfile>.
func runAnalyse(args []string) int {
	if len(args) != 1 {
		fmt.Fprint(os.Stderr, "usage: pgTestBuilder analyse <detailed log file>\n")
		return exitSetupFail
	}
	path, _ := filepath.Abs(args[0])
	a, err := AnalyseLogFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", path, err)
		return exitSetupFail
	}
	dataShared = isSharedDataDir(path)
	if dataShared {
		setSharedUmask()
	}
	fmt.Print(a.OverviewText())
	pdf, err := a.WriteReport(filepath.Dir(path))
	if err != nil {
		fmt.Fprintf(os.Stderr, "the report could not be written: %v\n", err)
		return exitFailed
	}
	fmt.Printf("\nReport: %s (also as .md)\n", pdf)
	return exitOK
}

// cliLog writes timestamped lines to the console and the log file.
type cliLog struct {
	w []io.Writer
}

func (l *cliLog) say(format string, args ...any) {
	msg := redactValues(fmt.Sprintf(format, args...)) // never data values in the run log (DATA-003)
	dlog("log", "", -1, -1, msg)
	line := time.Now().Format("15:04:05") + "  " + msg + "\n"
	for _, w := range l.w {
		io.WriteString(w, line)
	}
}

func runProfile(args []string) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	profPath := fs.String("profile", "", "profile file")
	target := fs.String("target", "", "target schema(s), as a check")
	logLevel := fs.String("log", "normal", "normal, detailed or diagnostic")
	srcIdxMode := fs.String("source-indexes", "advice", "advice or create")
	dropDependents := fs.Bool("drop-dependents", false, "also drop objects in other schemas that depend on the target")
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return exitSetupFail
	}
	log := &cliLog{w: []io.Writer{os.Stdout}}
	diagLog := "" // the diagnostic log of this run (--log diagnostic)
	fail := func(code int, format string, a ...any) int {
		log.say("STOPPED: "+format, a...)
		log.say("Exit code %d: %s", code, exitText(code))
		return code
	}
	if *srcIdxMode != "advice" && *srcIdxMode != "create" {
		fmt.Fprintf(os.Stderr, "--source-indexes %s: use advice or create\n", *srcIdxMode)
		return exitSetupFail
	}
	if *logLevel != "normal" && *logLevel != "detailed" && *logLevel != "diagnostic" {
		fmt.Fprintf(os.Stderr, "--log %s: use normal, detailed or diagnostic\n", *logLevel)
		return exitSetupFail
	}
	if *profPath == "" || *target == "" || fs.NArg() > 0 {
		fmt.Fprint(os.Stderr, "usage: pgTestBuilder run --profile <profile.json> --target <schema[,schema...]> [--log detailed] [--source-indexes create] [--drop-dependents]\n(pgTestBuilder help for more)\n")
		return exitSetupFail
	}

	// ---------------------------------------------------------- files
	path, _ := filepath.Abs(*profPath)
	prof, err := LoadProfile(path)
	if err != nil || prof == nil {
		if err == nil {
			err = errors.New("file not found")
		}
		return fail(exitSetupFail, "profile %s: %v", path, err)
	}
	base := filepath.Dir(filepath.Dir(path)) // the folder with profiles/, policies/, audit/
	auditDir := filepath.Join(base, "audit")
	src, tgt := prof.Source, prof.Target

	// the log file next to the audit reports
	tgtList := tgt.SchemaList()
	dataShared = isSharedDataDir(base) // the shared data folder: new files asked group-writable
	if dataShared {
		setSharedUmask()
	}
	if err := mkdirData(auditDir); err == nil {
		name := fmt.Sprintf("%s_%s_run", schemaSetName(tgtList), time.Now().Format("20060102_150405"))
		if len(tgtList) == 0 {
			name = "run_" + time.Now().Format("20060102_150405")
		}
		// two runs in the same second get their own log (and detailed log)
		p, err := safeJoin(auditDir, name)
		if err != nil {
			log.say("Run log: %v", err)
			p = filepath.Join(auditDir, safeFileName("run_"+time.Now().Format("20060102_150405")))
		}
		f, b, err := createUnique(p, ".log", dataFilePerm(), "_detailed.log", "_DIAGNOSTIC.log")
		name = filepath.Base(b) + ".log"
		if err == nil {
			defer f.Close()
			log.w = append(log.w, f)
			defer func() { fmt.Fprintf(os.Stdout, "Log: %s\n", f.Name()) }()
		}
		if *logLevel == "detailed" {
			dpath := filepath.Join(auditDir, strings.TrimSuffix(name, ".log")+"_detailed.log")
			if dl, err := openDetailLog(dpath); err == nil {
				dlogCur.Store(dl)
				defer dl.Close() // kept: nobody sees a scheduled run before it ends
				defer func() { fmt.Fprintf(os.Stdout, "Detailed log: %s\n", dpath) }()
			} else {
				fmt.Fprintf(os.Stderr, "the detailed log could not be started: %v\n", err)
			}
		}
		if *logLevel == "diagnostic" {
			// DATA-003: everything, also values in error details; only for this user
			dpath := filepath.Join(auditDir, strings.TrimSuffix(name, ".log")+"_DIAGNOSTIC.log")
			if dl, err := openDiagnosticLog(dpath); err == nil {
				dlogCur.Store(dl)
				diagLog = dpath
				defer dl.Close()
				defer func() { fmt.Fprintf(os.Stdout, "Diagnostic log (may contain data values; do not share): %s\n", dpath) }()
			} else {
				fmt.Fprintf(os.Stderr, "the diagnostic log could not be started: %v\n", err)
			}
		}
	}
	log.say("pgTestBuilder %s: run %s (OS user %s)", version, path, osUser())
	if diagLog != "" {
		log.say("Diagnostic logging on (by %s): %s (may contain data values; do not share)", osUser(), diagLog)
	}
	if dlogActive() {
		dlogStartInfo("command line: run --profile "+path+" --target "+*target, "data folder: "+base)
	}

	if !src.IsSet() {
		return fail(exitSetupFail, "the profile has no source connection")
	}
	if !tgt.IsSet() || len(tgtList) == 0 {
		return fail(exitSetupFail, "the profile has no target: check the target in the window (Target...) and save the profile")
	}
	if !sameSchemaSet(splitSchemas(*target), tgtList) {
		return fail(exitSetupFail, "--target %s is not the target of the profile (%s): nothing was done", *target, tgt.Schema)
	}

	pol, err := LoadPolicy(filepath.Join(base, "policies"), prof.Policy)
	if err != nil {
		return fail(exitSetupFail, "masking policy: %v", err)
	}
	for _, n := range pol.Locales.Notes {
		log.say("Locales: %s", n)
	}
	// SEC-004: the data folder is for one group of equal DBAs
	for _, f := range []struct{ what, path string }{{"profile", path}, {"masking policy", pol.Path}} {
		if why := openToOthers(f.path); why != "" {
			log.say("⚠ The %s %s is %s: users outside the DBA group can change what this run does", f.what, f.path, why)
		}
	}
	if w, fix := dataFolderWarning(base, isSharedDataDir(base)); w != "" {
		log.say("⚠ %s", w)
		log.say("    To close them: %s", fix)
	}
	if prof.SavedBy != "" {
		log.say("Profile last saved by %s", prof.SavedText())
	}
	fp := policyFingerprint(pol)
	switch prof.PolicyFingerprint {
	case fp:
		log.say("Masking policy %s (fingerprint %s): the rules were saved with this policy", pol.Path, fp)
	case "":
		return fail(exitPolicy, "the profile does not record which masking policy its rules were made with: "+
			"open it in the window, check the masking rules and save it")
	default:
		return fail(exitPolicy, "the masking policy changed since the profile was saved (%s -> %s): "+
			"open the profile in the window, check the changes and save it", prof.PolicyFingerprint, fp)
	}

	entries, err := readPassfile(passfilePath())
	if err != nil {
		return fail(exitSetupFail, "%v", err)
	}
	for _, c := range []struct {
		what string
		cs   *ConnSettings
	}{{"source", &src}, {"target", &tgt}} {
		pw, ok := findPassword(entries, *c.cs)
		if !ok {
			return fail(exitSetupFail, "no line in %s for the %s %s:%s/%s user %s (host:port:database:user:password)",
				passfilePath(), c.what, c.cs.Host, portOr5432(c.cs.Port), c.cs.Database, c.cs.User)
		}
		c.cs.Password = pw
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// ---------------------------------------------------------- source
	log.say("Connecting to source %s, %s %s ...", src, schemaWord(src.Schema), src.Schema)
	srcInfo, checks, cat, err := runBackend.source(ctx, src)
	for _, ch := range checks {
		log.say("Source check: %s%s", ch.Mark(), ch.Msg)
	}
	if err == nil && checks.HasError() {
		err = errors.New("the source checks failed")
	}
	if err != nil {
		return fail(exitSetupFail, "source: %v", err)
	}
	log.say("Read %s %s: %d tables, %d foreign keys", schemaWord(src.Schema), src.Schema, len(cat.Names), len(cat.FKs))

	graph := BuildGraph(cat, prof)
	choices, notes := prof.ApplyTo(cat, Suggest(cat, graph))
	for _, n := range notes {
		log.say("Profile warning: %s", n)
	}
	// tables without rows: Ignore (not created) and Structure only (created empty)
	noRows := func(t string) bool { return !tableCopiesRows(choices, t) }
	var ignoredList, structList []string
	for _, n := range cat.Names {
		switch ch := choices[n]; {
		case ch != nil && ch.Class == ClassIgnore:
			ignoredList = append(ignoredList, n)
		case ch != nil && ch.Class == ClassStructure:
			structList = append(structList, n)
		}
	}

	// ---------------------------------------------------------- masking
	cols := DetectColumns(cat, pol, prof.VirtualFKs)
	for id, d := range prof.Detected { // content detection as saved in the profile
		if c := cols[id]; c != nil {
			c.Sampled = true
			c.Category, c.Reasons, c.JSONPaths = d.Category, append([]string(nil), d.Reasons...), d.JSONPaths
		}
	}
	masker, err := NewMasker(cat, cols, prof, pol, func(t string) bool { return !noRows(t) }, "pg_temp")
	if err != nil {
		return fail(exitSetupFail, "masking: %v", err)
	}
	mc := masker.Counts()
	notMasked := mc[MaskNoRule] + mc[MaskNotApplied]
	log.say("Masking: %d columns masked (%d partially), %d kept, %d not sensitive, %d sensitive-looking NOT masked (new random Build key)",
		mc[MaskMasked], masker.PartialCount(), mc[MaskKept], mc[MaskNotSensitive], notMasked)
	for _, w := range masker.Warnings() {
		log.say("Masking warning: %s", w)
	}
	if prof.DetectedAt != nil {
		log.say("Content detection: last run %s (as saved in the profile)", prof.DetectedAt.Format("2006-01-02 15:04"))
	}
	// the release check, as in the window; here nobody can build anyway with a
	// reason, so it stops (decisions are made beforehand in the window)
	rc := CheckRelease(releaseInput{cat: cat, masker: masker, prof: prof, pol: pol, copied: func(t string) bool { return !noRows(t) }})
	for _, w := range rc.Warnings {
		log.say("Masking warning: %s", w)
	}
	if !rc.OK() {
		code := exitUnmasked
		if rc.HasKind(RelPolicy) {
			code = exitPolicy
		}
		mode := ""
		if rc.Strict {
			mode = " (strict privacy mode)"
		}
		return fail(code, "release check%s: %s:\n%s\n%s", mode, strings.Join(rc.Summary(), "; "), strings.Join(rc.Lines(20), "\n"), rc.Advice())
	}
	log.say("Release check: %s", rc.Audit("", ""))

	// ---------------------------------------------------------- target
	log.say("Checking target %s, %s %s ...", tgt, schemaWord(tgt.Schema), tgt.Schema)
	reg, err := loadTargetRegistry(base)
	if err != nil {
		return fail(exitSetupFail, "registered test targets: %v", err)
	}
	if reg != nil {
		log.say("Registered test targets: %s (%d pattern(s))", reg.Path, len(reg.Allowed))
	}
	tgtInfo, tgtState, checks, err := runBackend.target(ctx, tgt, src, srcInfo, reg)
	for _, ch := range checks {
		log.say("Target check: %s%s", ch.Mark(), ch.Msg)
	}
	if err == nil && checks.HasError() {
		err = errors.New("the target checks failed")
	}
	if err != nil {
		return fail(exitSetupFail, "target: %v", err)
	}
	guard := &BuildGuard{Source: srcInfo, Target: tgtInfo, SrcSchemas: src.SchemaList(), Tgt: tgt, Registry: reg, DropBy: osUser()}
	if n := len(tgtState.External); n > 0 {
		if !*dropDependents {
			return fail(exitExternal, "%d object(s) in other schemas depend on the target and would be dropped by DROP SCHEMA ... CASCADE:\n%s\n"+
				"Remove the dependency, or run with --drop-dependents to drop them too", n, listShort(tgtState.External, 20))
		}
		guard.External, guard.DropReason = tgtState.External, "--drop-dependents on the command line"
		log.say("--drop-dependents: %d object(s) in other schemas are dropped too (accepted by %s):\n%s", n, osUser(), strings.Join(tgtState.External, "\n"))
	}

	// ---------------------------------------------------------- Build
	seed := rand.Uint64() % 1_000_000_000
	if prof.Seed != nil {
		seed = *prof.Seed
	} else {
		log.say("The profile has no seed: using the new random seed %d", seed)
	}
	x, err := NewSelector(cat, graph, prof, choices, seed, runBackend.selSchema)
	if err != nil {
		return fail(exitSetupFail, "selection: %v", err)
	}
	x.SetSlowLog(func(s string) { log.say("Slow: %s", s) })
	var tr Transformer = PassThrough{}
	if masker.Active() {
		tr = masker
	}
	// temporary source indexes: advice in the log, or created and dropped again
	var srcIdxCreated []*SourceIndex
	if runBackend.srcIndexes != nil {
		created, drop := cliSourceIndexes(ctx, log, src, cat, x, *srcIdxMode == "create")
		srcIdxCreated = created
		defer drop()
	}
	owner := src.User
	log.say("=== Building %s → %s %s %s (owner %s, seed %d) ===", src.Schema, tgt, schemaWord(tgt.Schema), tgt.Schema, owner, seed)
	start := time.Now()
	dlogBeginRun("build")
	plan, rep, res, err := runBackend.build(ctx, src, tgt, srcInfo.VersionNum, owner, ignoredList, structList, x, tr, guard)
	{
		outcome := "done"
		if err != nil {
			outcome = "failed"
			dlog("error", "", -1, -1, "Build failed: "+err.Error())
		}
		dlogEndRun(outcome, time.Since(start), runPhases(res, rep))
	}
	if rep != nil {
		for _, w := range rep.Warnings {
			log.say("Build warning: %s", w)
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return fail(exitFailed, "stopped (interrupt); the Build was rolled back, the target was not changed")
		}
		var ext *ExternalError
		if errors.As(err, &ext) {
			return fail(exitExternal, "%v", err)
		}
		return fail(exitFailed, "the Build failed and was rolled back, the target was not changed: %v", err)
	}
	took := time.Since(start).Round(time.Millisecond)
	sel, srcRows := res.Totals()
	log.say("Built %s %s in %s: %s rows copied (of ~%s), seed %d; %s",
		schemaWord(tgt.Schema), tgt.Schema, took, fmtCount(sel), fmtCount(srcRows), res.Seed, plan.Summary())
	log.say("Selection phases: %s", PhasesText(res.Phases))
	log.say("Build phases: %s", PhasesText(rep.Phases))

	locale := pol.Locale
	if prof.Locale != "" {
		locale = prof.Locale
	}
	audit := NewMaskAudit(masker, src, tgt, res.Seed, pol, locale, res, AuditContext{
		Tables: cat.Names, Choices: choices, VirtualFKs: prof.VirtualFKs, DetectedAt: prof.DetectedAt,
		PolicyStatus: "the rules were saved with this policy", Total: took, Report: rep, SourceServer: srcInfo.Product,
		SourceIndexes: SourceIndexAudit(srcIdxCreated), NotValidFKs: NotValidAudit(plan, rep),
		SourceIdentity: srcInfo.IdentityText(), TargetIdentity: tgtInfo.IdentityText(), ExternalDropped: guard.DropAudit(),
		ReleaseCheck: rc.Audit("", ""), DiagnosticLog: diagLog,
		ProfileSaved:     prof.SavedText(),
		SourceConnection: srcInfo.Security.AuditText(), TargetConnection: tgtInfo.Security.AuditText(),
		Logins: loginsAudit(src, tgt, srcInfo, tgtInfo, "the saved profile (command line)"),
	})
	if p, err := audit.Write(auditDir); err != nil {
		log.say("Masking audit report could not be written: %v", err)
	} else {
		log.say("Masking audit report: %s (also as .md, .pdf and .json)", p)
		for _, n := range audit.Notes {
			log.say("Masking audit report: %s", n)
		}
	}
	log.say("Exit code 0: %s", exitText(exitOK))
	return exitOK
}

// cliBackend is the database work of run; tests replace it (see cli_pg.go for
// the real one).
type cliBackend struct {
	// source connects, checks the source and reads the catalog
	source func(ctx context.Context, src ConnSettings) (ServerInfo, Checks, *Catalog, error)
	// target checks the target (rights, not the source itself)
	target func(ctx context.Context, tgt, src ConnSettings, srcInfo ServerInfo, reg *TargetRegistry) (ServerInfo, TargetState, Checks, error)
	// build selects, builds and copies, as Build in the window
	build func(ctx context.Context, src, tgt ConnSettings, version int, owner string, ignored, structOnly []string,
		x *Selector, tr Transformer, guard *BuildGuard) (*StructurePlan, *BuildReport, *SelectionResult, error)
	// selSchema holds the selection tables (pg_temp: the source session's own)
	selSchema string
	// srcIndexes finds the temporary source indexes that would help (nil: none)
	srcIndexes func(ctx context.Context, src ConnSettings, cat *Catalog, x *Selector) (*SourceIndexReport, error)
}

func exitText(code int) string {
	switch code {
	case exitOK:
		return "done"
	case exitFailed:
		return "the Build failed or was stopped; the target is unchanged"
	case exitUnmasked:
		return "the release check found masking problems; nothing was written"
	case exitPolicy:
		return "the masking policy changed since the profile was saved; nothing was written"
	case exitExternal:
		return "objects in other schemas depend on the target and would be dropped (see --drop-dependents); nothing was written"
	}
	return "arguments, profile, password file, connection or target check; nothing was written"
}

// sameSchemaSet: the same schema names, in any order.
func sameSchemaSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x, y := sortedCopy(a), sortedCopy(b)
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

func portOr5432(p string) string {
	if p == "" {
		return "5432"
	}
	return p
}

func firstN(list []string, n int) []string {
	if len(list) <= n {
		return list
	}
	return append(append([]string(nil), list[:n]...), fmt.Sprintf("... and %d more", len(list)-n))
}
