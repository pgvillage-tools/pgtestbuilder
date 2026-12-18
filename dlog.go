package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
)

// Detailed log (TODO item 3): a file with every SQL statement, every Build step,
// copy and selection round with its duration, so it can be seen exactly what
// the tool does and where the time goes. The Log tab is not changed.
//
// Line format, one line per event, tab-separated (the log analyser reads it):
//
//	time  run  kind  object  duration  rows  text
//
// e.g. 09:15:15.731  build#1  copy  customer_contacts  3m44.7s  849729  3,780 rows/s ...
// "-" = not applicable. Further lines of a multi-line text start with "    | ".
//
// Never written: data values, sampled values, passwords, the Build key (it goes
// to the source as COPY data, never in a statement: see setupMasking) and the
// values of query parameters (only their number).
//
// Lines go through a buffered channel to one writer goroutine, so neither the
// window nor a Build waits for the disk. When the log is off, dlog returns at
// once.

const dlogFormat = "time\trun\tkind\tobject\tduration\trows\ttext"

type dlogEntry struct {
	kind, object string
	d            time.Duration
	rows         int64
	text         string
}

type detailLog struct {
	path       string
	diagnostic bool // 1.5.0: full error details and SQL (may hold data values)
	f          *os.File
	ch         chan string
	flush      chan chan struct{}
	done       chan struct{}

	sendMu sync.RWMutex // senders hold RLock; Close takes Lock
	closed bool

	mu      sync.Mutex // run state
	run     string
	runs    map[string]int // number of runs per kind
	entries []dlogEntry    // timed steps of the current run
}

// dlogCur is the active detailed log (nil = off).
var dlogCur atomic.Pointer[detailLog]

// openDetailLog creates the file (appends when it exists) and starts the writer.
func openDetailLog(path string) (*detailLog, error) { return openLogFile(path, false) }

// openDiagnosticLog (1.5.0, DATA-003) creates a diagnostic log: everything,
// also error details and the full SQL of copied objects, which can hold data
// values. Only for the user (0600), also in the shared folder.
func openDiagnosticLog(path string) (*detailLog, error) { return openLogFile(path, true) }

func openLogFile(path string, diagnostic bool) (*detailLog, error) {
	if err := mkdirData(filepath.Dir(path)); err != nil {
		return nil, err
	}
	if err := notALink(path); err != nil {
		return nil, err
	}
	perm := dataFilePerm()
	if diagnostic {
		perm = 0o600
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, perm)
	if err != nil {
		return nil, err
	}
	if diagnostic {
		f.Chmod(0o600) // also when the file existed
	}
	l := &detailLog{path: path, diagnostic: diagnostic, f: f, ch: make(chan string, 16384), flush: make(chan chan struct{}), done: make(chan struct{}),
		run: "session", runs: map[string]int{}}
	go l.writer()
	if diagnostic {
		l.send("# DIAGNOSTIC: may contain data values; do not share\n")
	}
	l.send(fmt.Sprintf("# pgTestBuilder %s detailed log, started %s\n# %s\n", version,
		time.Now().Format("2006-01-02 15:04:05 MST"), dlogFormat))
	return l, nil
}

func (l *detailLog) writer() {
	w := bufio.NewWriterSize(l.f, 256<<10)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case s, ok := <-l.ch:
			if !ok {
				w.Flush()
				close(l.done)
				return
			}
			w.WriteString(s)
		case reply := <-l.flush:
			// everything sent before the request is in the channel or written
			for len(l.ch) > 0 {
				w.WriteString(<-l.ch)
			}
			w.Flush()
			close(reply)
		case <-tick.C:
			w.Flush()
		}
	}
}

func (l *detailLog) send(s string) {
	l.sendMu.RLock()
	if !l.closed {
		l.ch <- s
	}
	l.sendMu.RUnlock()
}

// Flush writes everything logged so far to the file (e.g. before analysing it).
func (l *detailLog) Flush() {
	l.sendMu.RLock()
	closed := l.closed
	l.sendMu.RUnlock()
	if closed {
		return
	}
	reply := make(chan struct{})
	select {
	case l.flush <- reply:
		<-reply
	case <-l.done:
	}
}

// Close writes what is left and closes the file.
func (l *detailLog) Close() error {
	if dlogCur.Load() == l {
		dlogCur.Store(nil)
	}
	l.sendMu.Lock()
	if l.closed {
		l.sendMu.Unlock()
		return nil
	}
	l.closed = true
	close(l.ch)
	l.sendMu.Unlock()
	<-l.done
	return l.f.Close()
}

// Size is the current size of the file.
func (l *detailLog) Size() int64 {
	if fi, err := os.Stat(l.path); err == nil {
		return fi.Size()
	}
	return 0
}

// RunsText says how many runs the file has, e.g. "2 Calculates, 1 Build".
func (l *detailLog) RunsText() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var parts []string
	for _, k := range []string{"calculate", "build", "detect"} {
		if n := l.runs[k]; n > 0 {
			name := strings.ToUpper(k[:1]) + k[1:]
			if n > 1 {
				name += "s"
			}
			parts = append(parts, fmt.Sprintf("%d %s", n, name))
		}
	}
	if len(parts) == 0 {
		return "no Calculate or Build"
	}
	return strings.Join(parts, ", ")
}

func dlogActive() bool { return dlogCur.Load() != nil }

// dlogDiagnostic: the active log is a diagnostic log (nothing is filtered).
func dlogDiagnostic() bool {
	l := dlogCur.Load()
	return l != nil && l.diagnostic
}

// kinds that are not steps of a run (not in "Where the time went")
var dlogNotTimed = map[string]bool{"sql": true, "explain": true, "log": true, "action": true, "phase": true,
	"connect": true, "error": true, "info": true, "summary": true, "progress": true, "run": true, "plan": true}

// dlog writes one line; d < 0 and rows < 0 are written as "-".
func dlog(kind, object string, d time.Duration, rows int64, text string) {
	l := dlogCur.Load()
	if l == nil {
		return
	}
	if !l.diagnostic {
		text = redactValues(text)
	}
	l.mu.Lock()
	run := l.run
	if d >= 0 && !dlogNotTimed[kind] {
		short := text
		if i := strings.IndexByte(short, '\n'); i >= 0 {
			short = short[:i]
		}
		l.entries = append(l.entries, dlogEntry{kind, object, d, rows, short})
	}
	l.mu.Unlock()
	l.send(dlogLine(time.Now(), run, kind, object, d, rows, text))
}

// dlogf is dlog without duration and rows.
func dlogf(kind, object, format string, args ...any) {
	if !dlogActive() {
		return
	}
	dlog(kind, object, -1, -1, fmt.Sprintf(format, args...))
}

func dlogLine(t time.Time, run, kind, object string, d time.Duration, rows int64, text string) string {
	clean := func(s string) string {
		if s == "" {
			return "-"
		}
		return strings.NewReplacer("\t", " ", "\n", " ", "\r", "").Replace(s)
	}
	dur, n := "-", "-"
	if d >= 0 {
		dur = fmtDetailDur(d)
	}
	if rows >= 0 {
		n = fmt.Sprint(rows)
	}
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\r", ""), "\n"), "\n")
	var b strings.Builder
	fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", t.Format("15:04:05.000"), clean(run), clean(kind), clean(object),
		dur, n, strings.ReplaceAll(lines[0], "\t", " "))
	for _, s := range lines[1:] {
		b.WriteString("    | ")
		b.WriteString(strings.ReplaceAll(s, "\t", "    "))
		b.WriteByte('\n')
	}
	return b.String()
}

// fmtDetailDur: 0.4ms, 12.3ms, 1.234s, 1m12.345s (time.ParseDuration reads them all).
func fmtDetailDur(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%.1fms", float64(d)/float64(time.Millisecond))
	}
	return d.Round(time.Millisecond).String()
}

// dlogBeginRun starts a numbered run (calculate#1, build#2, ...): its lines get
// this label and "Where the time went" covers its steps.
func dlogBeginRun(kind string) {
	l := dlogCur.Load()
	if l == nil {
		return
	}
	l.mu.Lock()
	l.runs[kind]++
	l.run = fmt.Sprintf("%s#%d", kind, l.runs[kind])
	l.entries = nil
	l.mu.Unlock()
	dlog("run", "", -1, -1, "start of "+l.run)
}

// dlogEndRun writes "Where the time went" for the current run and goes back to
// the session label. phases: the phase times of the run, in order.
func dlogEndRun(outcome string, total time.Duration, phases []PhaseTime) {
	l := dlogCur.Load()
	if l == nil {
		return
	}
	l.mu.Lock()
	run, entries := l.run, l.entries
	l.mu.Unlock()
	dlog("summary", "", total, -1, whereTheTimeWent(run, outcome, total, phases, entries))
	l.mu.Lock()
	l.run, l.entries = "session", nil
	l.mu.Unlock()
}

func whereTheTimeWent(run, outcome string, total time.Duration, phases []PhaseTime, entries []dlogEntry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "=== Where the time went (%s, %s, %s) ===\n", run, outcome, fmtDetailDur(total))
	share := func(d time.Duration) string {
		if total <= 0 {
			return "-"
		}
		return fmt.Sprintf("%.0f%%", 100*float64(d)/float64(total))
	}
	if len(phases) > 0 {
		fmt.Fprintf(&b, "%-28s %12s %6s\n", "Phase", "Time", "Share")
		for _, p := range phases {
			fmt.Fprintf(&b, "%-28s %12s %6s\n", p.Name, fmtDetailDur(p.D), share(p.D))
		}
	}
	sorted := append([]dlogEntry(nil), entries...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].d > sorted[j].d })
	if len(sorted) > 0 {
		fmt.Fprintf(&b, "Slowest %d steps:\n", min(20, len(sorted)))
		for _, e := range sorted[:min(20, len(sorted))] {
			what := e.kind + " " + e.object
			if e.rows >= 0 && !strings.HasSuffix(e.object, " rows)") {
				what += fmt.Sprintf(" (%s rows)", fmtCount(e.rows))
			}
			fmt.Fprintf(&b, "  %12s  %s\n", fmtDetailDur(e.d), what)
		}
		type agg struct {
			d time.Duration
			n int
		}
		per := map[string]*agg{}
		var kinds []string
		for _, e := range entries {
			a := per[e.kind]
			if a == nil {
				a = &agg{}
				per[e.kind] = a
				kinds = append(kinds, e.kind)
			}
			a.d += e.d
			a.n++
		}
		sort.SliceStable(kinds, func(i, j int) bool { return per[kinds[i]].d > per[kinds[j]].d })
		parts := make([]string, len(kinds))
		for i, k := range kinds {
			parts[i] = fmt.Sprintf("%s %s (%d)", k, fmtDetailDur(per[k].d), per[k].n)
		}
		b.WriteString("Per kind: " + strings.Join(parts, " · "))
	}
	return strings.TrimRight(b.String(), "\n")
}

// dlogStartInfo writes the facts that explain a log: version, system, folders.
func dlogStartInfo(lines ...string) {
	dlog("info", "", -1, -1, strings.Join(append([]string{
		fmt.Sprintf("pgTestBuilder %s on %s/%s (%s), OS user %s", version, runtime.GOOS, runtime.GOARCH, runtime.Version(), osUser()),
	}, lines...), "\n"))
}

// detailLogName: pgTestBuilder_<yyyymmdd>_<hhmm>_<OS user>.log in dir, with
// _2, _3 ... when that name exists (a second window in the same minute).
func detailLogName(dir string, t time.Time) string {
	base := safeFileName(fmt.Sprintf("pgTestBuilder_%s_%s", t.Format("20060102_1504"), osUser()))
	p := filepath.Join(dir, base+".log")
	for i := 2; ; i++ {
		if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
			return p
		}
		p = filepath.Join(dir, fmt.Sprintf("%s_%d.log", base, i))
	}
}

// ---------------------------------------------------------------- SQL tracer

// pgTracer writes every statement of a connection to the detailed log.
type pgTracer struct{ conn string }

type tracerKey struct{}

type tracerStart struct {
	t    time.Time
	sql  string
	args int
}

func (t pgTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if !dlogActive() {
		return ctx
	}
	return context.WithValue(ctx, tracerKey{}, tracerStart{time.Now(), data.SQL, len(data.Args)})
}

func (t pgTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	st, ok := ctx.Value(tracerKey{}).(tracerStart)
	if !ok || !dlogActive() {
		return
	}
	d := time.Since(st.t)
	sql := strings.TrimSpace(st.sql)
	switch sql {
	case "SAVEPOINT ptb_step", "RELEASE SAVEPOINT ptb_step", "ROLLBACK TO SAVEPOINT ptb_step",
		"SAVEPOINT ptb_sample", "RELEASE SAVEPOINT ptb_sample", "SAVEPOINT ptb_plan", "RELEASE SAVEPOINT ptb_plan":
		return // the step itself is logged
	}
	kind := "sql"
	if strings.HasPrefix(sql, "EXPLAIN ") {
		kind = "explain"
	}
	full := dlogDiagnostic()
	if !full {
		sql = shortenSQL(sql)
	}
	if st.args > 0 {
		sql = fmt.Sprintf("-- %d parameter(s)\n%s", st.args, sql)
	}
	if data.Err != nil {
		dlog(kind, t.conn, d, -1, sql)
		dlog("error", t.conn, -1, -1, dbErrorText(data.Err, full))
		return
	}
	dlog(kind, t.conn, d, data.CommandTag.RowsAffected(), sql)
}
