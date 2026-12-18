package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Log analyser (TODO item "Log analyser"): reads a detailed log (dlog.go) and
// sums it up per run: where the time went, per table, per kind of SQL, the
// errors, and two runs side by side. The file is read as a stream, so large
// logs need no more memory than their summary.

// LogLine is one event of the detailed log.
type LogLine struct {
	Time   string // hh:mm:ss.mmm
	Run    string
	Kind   string
	Object string
	D      time.Duration // -1: none
	Rows   int64         // -1: none
	Text   string        // first line
	More   []string      // further lines (only kept for sql and error lines)
}

// LogRun is one Calculate, Build or Detect (or the session around them).
type LogRun struct {
	Name, Start, End string
	Outcome          string
	Total            time.Duration
	Phases           []PhaseTime
	Steps            []LogStep
	Kinds            map[string]*LogAgg
	Tables           map[string]*LogTable
	Errors           int
}

// LogStep is a timed step (copy, select, index, ...).
type LogStep struct {
	Kind, Object string
	D            time.Duration
	Rows         int64
	Table        string // the table it belongs to (best effort)
}

// LogAgg sums durations.
type LogAgg struct {
	N   int
	D   time.Duration
	Max time.Duration
}

func (a *LogAgg) add(d time.Duration) {
	a.N++
	a.D += d
	a.Max = max(a.Max, d)
}

// LogTable sums the time of one table in a run.
type LogTable struct {
	Name     string
	Select   LogAgg
	Copy     LogAgg
	Keys     LogAgg // primary key, unique, index, foreign key, check on the table
	Analyze  LogAgg
	Rows     int64 // copied rows
	SelRows  int64 // rows found by the selection steps
	CopyText string
	Plan     string // top node of the copy plan (large tables), e.g. "Hash Join"
}

// LogError is an error line with the step around it.
type LogError struct {
	Time, Run, Where, Text string
}

// LogAnalysis is the result for one file.
type LogAnalysis struct {
	Path        string
	Size        int64
	Header      string
	First, Last string
	Lines       int
	Runs        []*LogRun // in order; "session" lines are not a run
	runByName   map[string]*LogRun
	SQL         map[string]*LogAgg // per kind of statement, all runs
	Errors      []LogError
	Warnings    int
	Info        []string
	SourceIdx   []LogLine // temporary source indexes: created, dropped, failed
}

var (
	reWhereHead = regexp.MustCompile(`^=== Where the time went \(([^,]+), ([^,]+), [^)]*\) ===`)
	reStepTable = regexp.MustCompile(`(?i)^(?:SAVEPOINT ptb_step;\s*)?(?:ALTER TABLE(?: ONLY)?|CREATE(?: UNIQUE)? INDEX \S+ ON(?: ONLY)?|CREATE TABLE|ANALYZE|COMMENT ON TABLE)\s+(\S+)`)
	reArrow     = regexp.MustCompile(`→\s*(\S+)\s*$`)
	reOf        = regexp.MustCompile(`(?:rows of|% of) (\S+)`)
)

// AnalyseLogFile reads and analyses a detailed log file.
func AnalyseLogFile(path string) (*LogAnalysis, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	a, err := AnalyseLog(f)
	if a != nil {
		a.Path = path
		if fi, err := f.Stat(); err == nil {
			a.Size = fi.Size()
		}
	}
	return a, err
}

// AnalyseLog reads a detailed log.
func AnalyseLog(r io.Reader) (*LogAnalysis, error) {
	a := &LogAnalysis{runByName: map[string]*LogRun{}, SQL: map[string]*LogAgg{}}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	var cur *LogLine
	var lastSQL string // the statement before a step (to find its table)
	var lastStep string
	flush := func() {
		if cur != nil {
			a.add(cur, &lastSQL, &lastStep)
			cur = nil
		}
	}
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "#"):
			if a.Header == "" {
				a.Header = strings.TrimSpace(strings.TrimPrefix(line, "#"))
			}
			continue
		case strings.HasPrefix(line, "    | "):
			if cur != nil && (cur.Kind == "sql" || cur.Kind == "error" || cur.Kind == "summary" || cur.Kind == "info" || cur.Kind == "plan") {
				if len(cur.More) < 400 {
					cur.More = append(cur.More, strings.TrimPrefix(line, "    | "))
				}
			}
			continue
		}
		p := strings.SplitN(line, "\t", 7)
		if len(p) < 7 {
			continue
		}
		flush()
		l := &LogLine{Time: p[0], Run: p[1], Kind: p[2], Object: dash2empty(p[3]), D: -1, Rows: -1, Text: p[6]}
		if p[4] != "-" {
			if d, err := time.ParseDuration(p[4]); err == nil {
				l.D = d
			}
		}
		if p[5] != "-" {
			if n, err := strconv.ParseInt(p[5], 10, 64); err == nil {
				l.Rows = n
			}
		}
		cur = l
	}
	flush()
	return a, sc.Err()
}

func dash2empty(s string) string {
	if s == "-" {
		return ""
	}
	return s
}

func (a *LogAnalysis) run(name string) *LogRun {
	r := a.runByName[name]
	if r == nil {
		r = &LogRun{Name: name, Kinds: map[string]*LogAgg{}, Tables: map[string]*LogTable{}}
		a.runByName[name] = r
		if name != "session" {
			a.Runs = append(a.Runs, r)
		}
	}
	return r
}

func (r *LogRun) table(n string) *LogTable {
	t := r.Tables[n]
	if t == nil {
		t = &LogTable{Name: n}
		r.Tables[n] = t
	}
	return t
}

func (a *LogAnalysis) add(l *LogLine, lastSQL, lastStep *string) {
	a.Lines++
	if a.First == "" {
		a.First = l.Time
	}
	a.Last = l.Time
	r := a.run(l.Run)
	if r.Start == "" {
		r.Start = l.Time
	}
	r.End = l.Time
	switch l.Kind {
	case "source index":
		a.SourceIdx = append(a.SourceIdx, *l)
		return
	case "info":
		if len(a.Info) == 0 { // the start information (later info lines are notes)
			a.Info = append([]string{l.Text}, l.More...)
		}
		return
	case "log":
		if strings.Contains(strings.ToLower(l.Text), "warning") {
			a.Warnings++
		}
		return
	case "summary":
		if m := reWhereHead.FindStringSubmatch(l.Text); m != nil {
			r.Outcome = m[2]
		}
		if l.D >= 0 {
			r.Total = l.D
		}
		return
	case "phase":
		name := l.Object
		if strings.HasPrefix(l.Text, "selection") {
			name = "selection: " + name
		}
		r.Phases = append(r.Phases, PhaseTime{name, max(l.D, 0)})
		return
	case "plan":
		if len(l.More) > 0 {
			node := strings.TrimSpace(l.More[0])
			if i := strings.Index(node, "  ("); i > 0 {
				node = node[:i]
			}
			r.table(l.Object).Plan = node
		}
		return
	case "error":
		r.Errors++
		text := l.Text
		if len(l.More) > 0 {
			text += "\n" + strings.Join(l.More, "\n")
		}
		a.Errors = append(a.Errors, LogError{Time: l.Time, Run: l.Run, Where: *lastStep, Text: text})
		return
	case "sql", "explain":
		sql := l.Text
		if len(l.More) > 0 && strings.HasPrefix(sql, "-- ") {
			sql = l.More[0] // "-- N parameter(s)" comes first
		}
		if strings.HasPrefix(sql, "SAVEPOINT ptb_step;") && len(l.More) > 0 {
			sql = l.More[0] // the statement of a Build step
		}
		*lastSQL = sql
		if l.D >= 0 {
			k := sqlKind(l.Kind, sql)
			agg := a.SQL[k]
			if agg == nil {
				agg = &LogAgg{}
				a.SQL[k] = agg
			}
			agg.add(l.D)
		}
		return
	}
	if l.D < 0 || dlogNotTimed[l.Kind] {
		return
	}
	// a timed step
	*lastStep = l.Kind + " " + l.Object
	st := LogStep{Kind: l.Kind, Object: l.Object, D: l.D, Rows: l.Rows}
	agg := r.Kinds[l.Kind]
	if agg == nil {
		agg = &LogAgg{}
		r.Kinds[l.Kind] = agg
	}
	agg.add(l.D)
	switch l.Kind {
	case "copy":
		st.Table = l.Object
		t := r.table(l.Object)
		t.Copy.add(l.D)
		t.Rows += max(l.Rows, 0)
		t.CopyText = l.Text
	case "analyze":
		st.Table = l.Object
		r.table(l.Object).Analyze.add(l.D)
	case "select":
		if n := selectTable(l.Object); n != "" {
			st.Table = n
			t := r.table(n)
			t.Select.add(l.D)
			t.SelRows += max(l.Rows, 0)
		}
	case "detect":
		st.Table = l.Object
	default: // Build steps: the table from the statement just before
		if m := reStepTable.FindStringSubmatch(*lastSQL); m != nil {
			st.Table = bareName(m[1])
			if keyKinds[l.Kind] {
				r.table(st.Table).Keys.add(l.D)
			}
		}
	}
	r.Steps = append(r.Steps, st)
}

// keyKinds: Build steps counted as "Keys" of their table.
var keyKinds = map[string]bool{"primary key": true, "unique": true, "index": true, "foreign key": true,
	"check": true, "exclusion": true, "constraint": true}

// selectTable: the table a selection step works on ("Down, round 1: a → b" is b).
func selectTable(step string) string {
	if m := reArrow.FindStringSubmatch(step); m != nil {
		return m[1]
	}
	if m := reOf.FindStringSubmatch(step); m != nil {
		return m[1]
	}
	return ""
}

// bareName: "schema"."table" -> table.
func bareName(s string) string {
	s = strings.TrimSuffix(strings.TrimSpace(s), "(")
	if i := strings.Index(s, "("); i > 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	return strings.Trim(parts[len(parts)-1], `"`)
}

// sqlKind groups statements by their first words.
func sqlKind(kind, sql string) string {
	if kind == "explain" {
		return "EXPLAIN"
	}
	f := strings.Fields(strings.ToUpper(sql))
	if len(f) == 0 {
		return "(empty)"
	}
	switch f[0] {
	case "CREATE", "ALTER", "DROP", "COMMENT", "GRANT", "REVOKE":
		w := f[0]
		for _, x := range f[1:] {
			if x == "UNIQUE" || x == "OR" || x == "REPLACE" || x == "TEMPORARY" || x == "TEMP" || x == "MATERIALIZED" {
				w += " " + x
				continue
			}
			w += " " + strings.Trim(x, "(")
			break
		}
		if f[0] == "ALTER" && strings.Contains(strings.ToUpper(sql), "FOREIGN KEY") {
			w += " (foreign key)"
		}
		return w
	}
	return f[0]
}

// ---------------------------------------------------------------- views

func (a *LogAnalysis) RunNames() []string {
	out := make([]string, len(a.Runs))
	for i, r := range a.Runs {
		out[i] = r.Name
	}
	return out
}

func (a *LogAnalysis) Run(name string) *LogRun { return a.runByName[name] }

// runTotal: the total of a run (from its summary, else first to last line).
func (r *LogRun) total() time.Duration {
	if r.Total > 0 {
		return r.Total
	}
	s, e := clockDur(r.Start), clockDur(r.End)
	if e > s {
		return e - s
	}
	return 0
}

func clockDur(s string) time.Duration {
	t, err := time.Parse("15:04:05.000", s)
	if err != nil {
		return 0
	}
	return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute +
		time.Duration(t.Second())*time.Second + time.Duration(t.Nanosecond())
}

func pct(d, total time.Duration) string {
	if total <= 0 {
		return "-"
	}
	return fmt.Sprintf("%.0f%%", 100*float64(d)/float64(total))
}

// OverviewText: the file, the session and its runs.
func (a *LogAnalysis) OverviewText() string {
	var b strings.Builder
	fmt.Fprintf(&b, "File:      %s (%s, %s events)\n", a.Path, fmtBytes(a.Size), fmtCount(int64(a.Lines)))
	if a.Header != "" {
		fmt.Fprintf(&b, "Log:       %s\n", a.Header)
	}
	if s, e := clockDur(a.First), clockDur(a.Last); e >= s {
		fmt.Fprintf(&b, "Session:   %s - %s (%s)\n", a.First, a.Last, fmtDetailDur(e-s))
	}
	fmt.Fprintf(&b, "Errors:    %d    Warnings (Log lines): %d\n", len(a.Errors), a.Warnings)
	if len(a.Info) > 0 {
		b.WriteString("\nStart information\n")
		for _, s := range a.Info {
			b.WriteString("  " + s + "\n")
		}
	}
	if len(a.SourceIdx) > 0 {
		b.WriteString("\nTemporary source indexes\n")
		for _, l := range a.SourceIdx {
			rows := ""
			if l.Rows >= 0 {
				rows = fmt.Sprintf(", %s rows", fmtCount(l.Rows))
			}
			fmt.Fprintf(&b, "  %s  %-40s %10s  %s%s\n", l.Time, trunc(l.Object, 40), durOrDash(l.D), l.Text, rows)
		}
	}
	b.WriteString("\nRuns\n")
	if len(a.Runs) == 0 {
		b.WriteString("  none (no Calculate, Build or Detect while the detailed log was on)\n")
	}
	fmt.Fprintf(&b, "  %-14s %-10s %-14s %12s %7s %7s\n", "Run", "Outcome", "Start", "Time", "Steps", "Errors")
	for _, r := range a.Runs {
		fmt.Fprintf(&b, "  %-14s %-10s %-14s %12s %7d %7d\n", r.Name, dashIf(r.Outcome), r.Start, fmtDetailDur(r.total()), len(r.Steps), r.Errors)
	}
	return b.String()
}

func dashIf(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// TimeText: where the time went in one run.
func (r *LogRun) TimeText() string {
	var b strings.Builder
	total := r.total()
	fmt.Fprintf(&b, "%s, %s, %s\n\n", r.Name, dashIf(r.Outcome), fmtDetailDur(total))
	if len(r.Phases) > 0 {
		fmt.Fprintf(&b, "%-30s %12s %6s\n", "Phase", "Time", "Share")
		var sum time.Duration
		for _, p := range r.Phases {
			fmt.Fprintf(&b, "%-30s %12s %6s\n", p.Name, fmtDetailDur(p.D), pct(p.D, total))
			sum += p.D
		}
		if rest := total - sum; total > 0 && rest > total/50 {
			fmt.Fprintf(&b, "%-30s %12s %6s\n", "(outside the phases)", fmtDetailDur(rest), pct(rest, total))
			if strings.HasPrefix(r.Name, "build#") {
				fmt.Fprintf(&b, "  connecting, reading the structure, masking setup, key tables, commit\n")
			} else {
				fmt.Fprintf(&b, "  connecting, creating the key tables, the snapshot\n")
			}
		}
		b.WriteString("\n")
	}
	steps := append([]LogStep(nil), r.Steps...)
	sort.SliceStable(steps, func(i, j int) bool { return steps[i].D > steps[j].D })
	if len(steps) > 0 {
		fmt.Fprintf(&b, "Slowest %d steps\n", min(20, len(steps)))
		for _, s := range steps[:min(20, len(steps))] {
			what := s.Kind + " " + s.Object
			if s.Rows >= 0 && !strings.HasSuffix(s.Object, " rows)") {
				what += fmt.Sprintf(" (%s rows)", fmtCount(s.Rows))
			}
			fmt.Fprintf(&b, "  %12s  %6s  %s\n", fmtDetailDur(s.D), pct(s.D, total), what)
		}
		b.WriteString("\n")
	}
	if len(r.Kinds) > 0 {
		fmt.Fprintf(&b, "%-16s %7s %12s %6s %12s %12s\n", "Per kind", "Steps", "Total", "Share", "Average", "Max")
		for _, k := range sortedKinds(r.Kinds) {
			a := r.Kinds[k]
			fmt.Fprintf(&b, "%-16s %7d %12s %6s %12s %12s\n", k, a.N, fmtDetailDur(a.D), pct(a.D, total),
				fmtDetailDur(a.D/time.Duration(max(a.N, 1))), fmtDetailDur(a.Max))
		}
	}
	return b.String()
}

func sortedKinds(m map[string]*LogAgg) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Slice(ks, func(i, j int) bool {
		if m[ks[i]].D != m[ks[j]].D {
			return m[ks[i]].D > m[ks[j]].D
		}
		return ks[i] < ks[j]
	})
	return ks
}

// Table sort orders for TablesText.
const (
	SortTableTotal  = "total time"
	SortTableCopy   = "copy time"
	SortTableSelect = "selection time"
	SortTableKeys   = "keys and indexes"
	SortTableRows   = "rows copied"
	SortTableName   = "name"
)

var TableSorts = []string{SortTableTotal, SortTableCopy, SortTableSelect, SortTableKeys, SortTableRows, SortTableName}

func (t *LogTable) total() time.Duration { return t.Select.D + t.Copy.D + t.Keys.D + t.Analyze.D }

// TablesText: per table selection, copy, keys and analyze time; filter: part of the name.
func (r *LogRun) TablesText(sortBy, filter string) string {
	var list []*LogTable
	f := strings.ToLower(strings.TrimSpace(filter))
	for _, t := range r.Tables {
		if f == "" || strings.Contains(strings.ToLower(t.Name), f) {
			list = append(list, t)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		switch sortBy {
		case SortTableCopy:
			if a.Copy.D != b.Copy.D {
				return a.Copy.D > b.Copy.D
			}
		case SortTableSelect:
			if a.Select.D != b.Select.D {
				return a.Select.D > b.Select.D
			}
		case SortTableKeys:
			if a.Keys.D != b.Keys.D {
				return a.Keys.D > b.Keys.D
			}
		case SortTableRows:
			if a.Rows != b.Rows {
				return a.Rows > b.Rows
			}
		case SortTableName:
		default:
			if a.total() != b.total() {
				return a.total() > b.total()
			}
		}
		return a.Name < b.Name
	})
	var b strings.Builder
	plans := false
	for _, t := range list {
		plans = plans || t.Plan != ""
	}
	fmt.Fprintf(&b, "%-32s %10s %10s %11s %10s %9s %10s %12s", "Table", "Selection", "Copy", "Rows", "Rows/s", "Keys", "Analyze", "Total")
	if plans {
		b.WriteString("  Copy plan")
	}
	b.WriteString("\n")
	for _, t := range list {
		rate := "-"
		if t.Copy.D > 0 && t.Rows > 0 {
			rate = fmtCount(int64(float64(t.Rows) / t.Copy.D.Seconds()))
		}
		rows := "-"
		if t.Copy.N > 0 {
			rows = fmtCount(t.Rows)
		}
		fmt.Fprintf(&b, "%-32s %10s %10s %11s %10s %9s %10s %12s", trunc(t.Name, 32), durOrDash(t.Select.D), durOrDash(t.Copy.D),
			rows, rate, durOrDash(t.Keys.D), durOrDash(t.Analyze.D), fmtDetailDur(t.total()))
		if plans {
			b.WriteString("  " + dashIf(t.Plan))
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "\n%d of %d tables. Keys: primary key, unique, index, foreign key and check steps on the table.", len(list), len(r.Tables))
	if plans {
		b.WriteString("\nCopy plan: the top of the plan PostgreSQL chose for the copy of tables above 100,000 rows (the full plan is in the log).")
	}
	return b.String()
}

func durOrDash(d time.Duration) string {
	if d <= 0 {
		return "-"
	}
	return fmtDetailDur(d)
}

func trunc(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// SQLText: statements of all runs per kind.
func (a *LogAnalysis) SQLText() string {
	var b strings.Builder
	var total time.Duration
	for _, g := range a.SQL {
		total += g.D
	}
	fmt.Fprintf(&b, "%-34s %8s %12s %6s %12s %12s\n", "Statement", "Count", "Total", "Share", "Average", "Max")
	for _, k := range sortedKinds(a.SQL) {
		g := a.SQL[k]
		fmt.Fprintf(&b, "%-34s %8d %12s %6s %12s %12s\n", trunc(k, 34), g.N, fmtDetailDur(g.D), pct(g.D, total),
			fmtDetailDur(g.D/time.Duration(max(g.N, 1))), fmtDetailDur(g.Max))
	}
	fmt.Fprintf(&b, "\nAll statements on source and target, all runs: %s in total (time in the database plus the round trip).", fmtDetailDur(total))
	return b.String()
}

// ErrorsText: every error with its run and the step before it.
func (a *LogAnalysis) ErrorsText() string {
	if len(a.Errors) == 0 {
		return "No errors."
	}
	var b strings.Builder
	for i, e := range a.Errors {
		if i == 500 {
			fmt.Fprintf(&b, "... and %d more\n", len(a.Errors)-500)
			break
		}
		fmt.Fprintf(&b, "%s  %s", e.Time, e.Run)
		if e.Where != "" {
			fmt.Fprintf(&b, "  after: %s", e.Where)
		}
		b.WriteString("\n    " + strings.ReplaceAll(e.Text, "\n", "\n    ") + "\n\n")
	}
	return b.String()
}

// CompareText: two runs side by side, per phase, per kind and per table.
func CompareText(x, y *LogRun) string {
	if x == nil || y == nil {
		return "Choose two runs."
	}
	var b strings.Builder
	diff := func(a, c time.Duration) string {
		d := c - a
		s := fmtDetailDur(absDur(d))
		switch {
		case d > 0:
			s = "+" + s
		case d < 0:
			s = "-" + s
		default:
			return "0"
		}
		if a > 0 {
			s += fmt.Sprintf(" (%+.0f%%)", 100*float64(d)/float64(a))
		}
		return s
	}
	row := func(name string, a, c time.Duration) {
		fmt.Fprintf(&b, "%-30s %12s %12s  %s\n", trunc(name, 30), durOrDash(a), durOrDash(c), diff(a, c))
	}
	fmt.Fprintf(&b, "%-30s %12s %12s  %s\n", "", x.Name, y.Name, "Difference")
	row("Total", x.total(), y.total())
	b.WriteString("\nPhases\n")
	var names []string
	seen := map[string]bool{}
	pmap := func(r *LogRun) map[string]time.Duration {
		m := map[string]time.Duration{}
		for _, p := range r.Phases {
			m[p.Name] += p.D
			if !seen[p.Name] {
				seen[p.Name] = true
				names = append(names, p.Name)
			}
		}
		return m
	}
	px, py := pmap(x), pmap(y)
	for _, n := range names {
		row(n, px[n], py[n])
	}
	b.WriteString("\nPer kind\n")
	kinds := map[string]bool{}
	for k := range x.Kinds {
		kinds[k] = true
	}
	for k := range y.Kinds {
		kinds[k] = true
	}
	all := map[string]*LogAgg{}
	for k := range kinds {
		all[k] = &LogAgg{}
		if a := x.Kinds[k]; a != nil {
			all[k].D += a.D
		}
		if a := y.Kinds[k]; a != nil {
			all[k].D += a.D
		}
	}
	get := func(m map[string]*LogAgg, k string) time.Duration {
		if a := m[k]; a != nil {
			return a.D
		}
		return 0
	}
	for _, k := range sortedKinds(all) {
		row(k, get(x.Kinds, k), get(y.Kinds, k))
	}
	b.WriteString("\nTables (largest difference first, top 30)\n")
	type td struct {
		n    string
		a, c time.Duration
	}
	var tl []td
	tn := map[string]bool{}
	for n := range x.Tables {
		tn[n] = true
	}
	for n := range y.Tables {
		tn[n] = true
	}
	for n := range tn {
		var a, c time.Duration
		if t := x.Tables[n]; t != nil {
			a = t.total()
		}
		if t := y.Tables[n]; t != nil {
			c = t.total()
		}
		tl = append(tl, td{n, a, c})
	}
	sort.Slice(tl, func(i, j int) bool {
		di, dj := absDur(tl[i].c-tl[i].a), absDur(tl[j].c-tl[j].a)
		if di != dj {
			return di > dj
		}
		return tl[i].n < tl[j].n
	})
	for _, t := range tl[:min(30, len(tl))] {
		row(t.n, t.a, t.c)
	}
	return b.String()
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// ---------------------------------------------------------------- report

// Markdown: the analysis as a report (also made into a PDF).
func (a *LogAnalysis) Markdown() string {
	var b strings.Builder
	b.WriteString("<!-- pdf-style: text=1E2A3A heading=1E2A3A accent=E8A020 section=1E2A3A section-text=FFFFFF " +
		"table-head=1E2A3A table-head-text=FFFFFF stripe=EEF1F4 lines=D4DAE2 quote-fill=EEF1F4 muted=6B7A8D -->\n\n")
	fmt.Fprintf(&b, "# Log analysis: %s\n\n", filepath.Base(a.Path))
	fmt.Fprintf(&b, "pgTestBuilder %s, %s\n\n", version, time.Now().Format("2006-01-02 15:04"))
	b.WriteString("## Overview\n\n```text\n" + a.OverviewText() + "```\n\n")
	for _, r := range a.Runs {
		b.WriteString("## Where the time went: " + r.Name + "\n\n```text\n" + r.TimeText() + "\n```\n\n")
		if len(r.Tables) > 0 {
			b.WriteString("### Tables (top 40 by total time)\n\n```text\n" + firstLines(r.TablesText(SortTableTotal, ""), 41) + "\n```\n\n")
		}
	}
	if len(a.SQL) > 0 {
		b.WriteString("## SQL statements\n\n```text\n" + a.SQLText() + "\n```\n\n")
	}
	b.WriteString("## Errors\n\n```text\n" + a.ErrorsText() + "\n```\n\n")
	var builds, calcs []*LogRun
	for _, r := range a.Runs {
		switch {
		case strings.HasPrefix(r.Name, "build#"):
			builds = append(builds, r)
		case strings.HasPrefix(r.Name, "calculate#"):
			calcs = append(calcs, r)
		}
	}
	for _, set := range [][]*LogRun{calcs, builds} {
		if len(set) >= 2 {
			x, y := set[len(set)-2], set[len(set)-1]
			b.WriteString("## Compare " + x.Name + " and " + y.Name + "\n\n```text\n" + CompareText(x, y) + "\n```\n\n")
		}
	}
	return b.String()
}

func firstLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) <= n {
		return s
	}
	return strings.Join(lines[:n], "\n") + "\n..."
}

// WriteReport writes <log name>_analysis.md and .pdf into dir; it returns the PDF path.
func (a *LogAnalysis) WriteReport(dir string) (string, error) {
	if err := mkdirData(dir); err != nil {
		return "", err
	}
	base, err := safeJoin(dir, strings.TrimSuffix(filepath.Base(a.Path), filepath.Ext(a.Path))+"_analysis")
	if err != nil {
		return "", err
	}
	// filtered as a normal log, also when a diagnostic log was analysed (DATA-003)
	md := filterReportText(a.Markdown())
	if err := writeDataFile(base+".md", []byte(md)); err != nil {
		return "", err
	}
	pdf, _ := markdownPDF(md, dir, time.Now())
	if err := writeDataFile(base+".pdf", pdf); err != nil {
		return "", err
	}
	return base + ".pdf", nil
}
