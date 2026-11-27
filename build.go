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
func ExecutePlan(ctx context.Context, tx TxExec, p *StructurePlan, load Loader, progress func(string)) (*BuildReport, error) {
	rep := &BuildReport{Warnings: append([]string(nil), p.Warnings...)}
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
		// One Build per set of target schemas at a time (GUI or command line):
		// a second one stops here instead of overwriting the first.
		"DO $$BEGIN IF NOT pg_try_advisory_xact_lock(hashtext(" + quoteLiteral("pgTestBuilder:"+strings.Join(sortedCopy(p.TargetSchemas()), ",")) +
			")) THEN RAISE EXCEPTION 'another Build into these target schemas is running'; END IF; END$$",
	} {
		say(firstLine(s))
		if err := tx.Exec(ctx, s); err != nil {
			return rep, fmt.Errorf("%s: %w", s, err)
		}
	}
	// all target schemas first: foreign keys and views may point from one to another
	for _, t := range p.TargetSchemas() {
		for _, sql := range []string{"DROP SCHEMA IF EXISTS " + quoteIdent(t) + " CASCADE", "CREATE SCHEMA " + quoteIdent(t)} {
			say(sql)
			if err := tx.Exec(ctx, sql); err != nil {
				return rep, fmt.Errorf("%s: %w", sql, err)
			}
		}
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
