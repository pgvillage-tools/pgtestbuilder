package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// TxExec runs statements inside the open target transaction.
type TxExec interface {
	Exec(ctx context.Context, sql string) error
}

// sqlState returns the SQLSTATE of a database error (pgconn.PgError has SQLState()).
func sqlState(err error) string {
	var s interface{ SQLState() string }
	if errors.As(err, &s) {
		return s.SQLState()
	}
	return ""
}

// StepError is a statement that failed for good.
type StepError struct {
	Step Step
	Err  error
}

// BuildError lists all statements that could not be run.
type BuildError struct{ Failed []StepError }

func (e *BuildError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d statement(s) failed:\n", len(e.Failed))
	for i, f := range e.Failed {
		if i == 10 {
			fmt.Fprintf(&b, "... and %d more (see the log)\n", len(e.Failed)-10)
			break
		}
		fmt.Fprintf(&b, "• %s %s: %v\n", f.Step.Kind, f.Step.Name, f.Err)
	}
	return strings.TrimRight(b.String(), "\n")
}

// RunSteps runs each step in a savepoint. With retry, steps that fail are run
// again after the others, as long as each round gets at least one more step
// through (objects that need other objects first). Failures of steps with Skip
// or a tolerated SQLSTATE become warnings; other failures are returned.
func RunSteps(ctx context.Context, tx TxExec, steps []Step, retry bool, progress func(done, total int, s Step), timed func(s Step, d time.Duration)) ([]string, error) {
	var warnings []string
	pending := steps
	done, total := 0, len(steps)
	for round := 1; ; round++ {
		var failed []StepError
		ok := 0
		for _, st := range pending {
			if err := ctx.Err(); err != nil {
				return warnings, err
			}
			if progress != nil {
				progress(done, total, st)
			}
			// One round trip per step: the savepoint, the statement and the
			// release go as one multi-statement query (simple protocol, no
			// parameters). When the statement fails, the transaction is aborted
			// after the savepoint was set, so ROLLBACK TO SAVEPOINT below works as
			// with separate calls. The newline ends a trailing "--" comment.
			t0 := time.Now()
			err := tx.Exec(ctx, "SAVEPOINT ptb_step;\n"+st.SQL+"\n;\nRELEASE SAVEPOINT ptb_step")
			if timed != nil {
				timed(st, time.Since(t0))
			}
			if err == nil {
				ok++
				done++
				continue
			}
			if rerr := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT ptb_step"); rerr != nil {
				return warnings, fmt.Errorf("%v (after: %w)", rerr, err)
			}
			if code := sqlState(err); code != "" && contains(st.Tolerate, code) {
				warnings = append(warnings, fmt.Sprintf("%s %s skipped: %v", st.Kind, st.Name, err))
				done++
				continue
			}
			failed = append(failed, StepError{st, err})
		}
		if len(failed) == 0 {
			return warnings, nil
		}
		if retry && ok > 0 {
			pending = pending[:0:0]
			for _, f := range failed {
				pending = append(pending, f.Step)
			}
			continue
		}
		var hard []StepError
		for _, f := range failed {
			if f.Step.Skip != "" {
				warnings = append(warnings, fmt.Sprintf("%s %s skipped (%s): %v", f.Step.Kind, f.Step.Name, f.Step.Skip, f.Err))
				done++
			} else {
				hard = append(hard, f)
			}
		}
		if len(hard) > 0 {
			return warnings, &BuildError{hard}
		}
		return warnings, nil
	}
}

// Loader copies the data between the Pre and Post phase (stage 5); nil = structure only.
type Loader func(ctx context.Context, tx TxExec) error

// BuildReport is the outcome of a build.
type BuildReport struct {
	Warnings []string
	Review   []string // definitions to review (StructurePlan.Review)
	Rewrites []string // 1.5.1: definitions pgTestBuilder changed (StructurePlan.Rewrites)
	Phases   []PhaseTime
	Steps    []StepTime // DDL steps of 1 second or more (keys, indexes, foreign keys, ...)
	Copies   []CopyTime // data copy per table
}

// CopyTime is the data copy of one table.
type CopyTime struct {
	Table string        `json:"table"`
	Rows  int64         `json:"rows"`
	D     time.Duration `json:"duration_ns"`
}

// ExecutePlan rebuilds the target schema inside the open transaction.
// buildLockKey is the first half of pgTestBuilder's advisory locks ("PTB!"),
// so they cannot meet the advisory locks of other applications.
const buildLockKey = 0x50544221

// dropLockTimeout: how long the DROP of a target schema waits for another
// session that uses it.
const dropLockTimeout = "30s"

// buildLockSQL takes one transaction-level advisory lock per target schema, in
// sorted order: a second Build into any of the same schemas (GUI or command
// line, also with an overlapping set) stops at once. Advisory locks are per
// database, so the same name in another database does not count.
func buildLockSQL(schemas []string) string {
	var b strings.Builder
	b.WriteString("DO $$BEGIN\n")
	for _, s := range sortedCopy(schemas) {
		fmt.Fprintf(&b, "  IF NOT pg_try_advisory_xact_lock(%d, hashtext(%s)) THEN\n"+
			"    RAISE EXCEPTION 'another Build into schema %% is running', %s USING ERRCODE = '55P03';\n  END IF;\n",
			buildLockKey, quoteLiteral(s), quoteLiteral(s))
	}
	b.WriteString("END$$")
	return b.String()
}

// ExecutePlan rebuilds the target schema inside the open transaction. guard (may
// be nil) runs after the locks and before the first destructive statement: the
// checks of BuildGuard on this transaction.
func ExecutePlan(ctx context.Context, tx TxExec, p *StructurePlan, load Loader, guard func(ctx context.Context) error, progress func(string)) (*BuildReport, error) {
	rep := &BuildReport{Warnings: append([]string(nil), p.Warnings...), Review: append([]string(nil), p.Review...),
		Rewrites: append([]string(nil), p.Rewrites...)}
	say := func(s string) {
		if progress != nil {
			progress(s)
		}
	}
	phaseStart := time.Now()
	mark := func(name string) {
		d := time.Since(phaseStart)
		rep.Phases = append(rep.Phases, PhaseTime{name, d})
		dlog("phase", name, d, -1, "Build phase done")
		phaseStart = time.Now()
	}
	for _, s := range []string{
		"SET LOCAL check_function_bodies = off",
		// More memory for index builds, key and foreign key checks (this transaction only).
		"SET LOCAL maintenance_work_mem = '1GB'",
		"SET LOCAL work_mem = '256MB'",
		"SELECT set_config('search_path', " + quoteLiteral(p.searchPath()) + ", true)",
	} {
		say(firstLine(s))
		if err := tx.Exec(ctx, s); err != nil {
			return rep, fmt.Errorf("%s: %w", s, err)
		}
	}
	say("Locking the target schemas")
	if err := tx.Exec(ctx, buildLockSQL(p.TargetSchemas())); err != nil {
		return rep, errors.New(pgMessage(err))
	}
	if guard != nil {
		say("Checking the target again")
		if err := guard(ctx); err != nil {
			return rep, err
		}
	}
	// all target schemas first: foreign keys and views may point from one to another
	if err := tx.Exec(ctx, "SET LOCAL lock_timeout = '"+dropLockTimeout+"'"); err != nil {
		return rep, err
	}
	for _, t := range p.TargetSchemas() {
		for _, sql := range []string{"DROP SCHEMA IF EXISTS " + quoteIdent(t) + " CASCADE", "CREATE SCHEMA " + quoteIdent(t)} {
			say(sql)
			if err := tx.Exec(ctx, sql); err != nil {
				if sqlState(err) == "55P03" {
					return rep, fmt.Errorf("another session is using schema %s (waited %s): close it and try again", t, dropLockTimeout)
				}
				return rep, fmt.Errorf("%s: %w", sql, err)
			}
		}
	}
	if err := tx.Exec(ctx, "SET LOCAL lock_timeout = 0"); err != nil {
		return rep, err
	}
	phase := func(name string, steps []Step, retry bool) error {
		w, err := RunSteps(ctx, tx, steps, retry, func(done, total int, s Step) {
			say(fmt.Sprintf("%s %d/%d: %s %s", name, done+1, total, s.Kind, s.Name))
		}, func(s Step, d time.Duration) {
			dlog(s.Kind, s.Name, d, -1, name)
			if d >= time.Second {
				rep.Steps = append(rep.Steps, StepTime{Step: s.Kind + " " + s.Name, D: d})
			}
		})
		rep.Warnings = append(rep.Warnings, w...)
		return err
	}
	if err := phase("Structure", p.Pre, true); err != nil {
		return rep, err
	}
	mark("structure")
	if load != nil {
		if err := load(ctx, tx); err != nil {
			return rep, err
		}
		mark("data copy")
	}
	if err := phase("Keys, indexes and views", p.Post, true); err != nil {
		return rep, err
	}
	mark("keys, indexes, views")
	if err := phase("Finishing", p.Final, false); err != nil {
		return rep, err
	}
	mark("comments, grants, refresh")
	if load != nil {
		// Fresh statistics for the copied data (before the owner changes: ANALYZE
		// needs the owner's rights).
		for i, t := range p.Tables {
			name := t.Name
			if len(p.Pairs) > 1 {
				name = t.Schema + "." + t.Name
			}
			say(fmt.Sprintf("Analyze %d/%d: %s", i+1, len(p.Tables), name))
			t0 := time.Now()
			if err := tx.Exec(ctx, "ANALYZE "+t.String()); err != nil {
				return rep, fmt.Errorf("ANALYZE %s: %w", name, err)
			}
			dlog("analyze", name, time.Since(t0), -1, "ANALYZE")
		}
	}
	if load != nil {
		mark("analyze")
	}
	if err := phase("Owners", p.Owners, false); err != nil {
		return rep, err
	}
	mark("owners")
	return rep, nil
}

func sortedCopy(list []string) []string {
	out := append([]string(nil), list...)
	sort.Strings(out)
	return out
}
