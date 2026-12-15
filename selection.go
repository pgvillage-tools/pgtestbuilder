package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// The selection decides which rows are copied. It works with one key table per
// copied table ("sel_N": the key columns of the selected rows + how and when they
// were selected), filled with SQL on the source:
//
//  1. Full tables: all rows. Driving tables: X % of the rows, chosen by a hash of
//     the key and the seed (same seed + same data = same rows).
//  2. Down: rows of child tables that belong to driving rows (and to rows reached
//     this way), along followed relationships, until nothing new is added.
//     Down never adds rows to Full or driving tables.
//  3. Orphans of virtual FKs with "leave out" are removed.
//  4. Up: every parent row that a selected row needs, recursively. Parents are
//     never followed down again.
//
// ptb_via: f = full, d = driving, c = child (down), p = parent (up)

// SQLRunner runs SQL on the source; implemented with pgx (and with psql in tests).
type SQLRunner interface {
	Exec(ctx context.Context, sql string) (int64, error)
	QueryInts(ctx context.Context, sql string) ([]int64, error)
}

// Explainer is an SQLRunner that can show the plan of a statement without
// running it (EXPLAIN without ANALYZE: nothing is executed or changed).
type Explainer interface {
	Explain(ctx context.Context, sql string) (string, error)
}

const (
	maxIterations = 10000
	upStart       = 1_000_000 // gen numbers of the up phase start here
)

type selTable struct {
	Name     string
	Class    Class
	Percent  float64
	Sel      string   // qualified name of the key table
	Src      string   // qualified name of the source table
	Keys     []string // key columns in the source (primary key, or ctid / tableoid+ctid)
	KeyTypes []string
	ByCtid   bool
	// Carry: columns of this table that up-steps need (foreign key columns). They
	// are stored in the key table when a row is selected, so finding the parents
	// later needs no second pass over the (large) source table.
	Carry      []string
	CarryTypes []string
}

func (t *selTable) carryIndex(col string) int {
	for i, c := range t.Carry {
		if c == col {
			return i
		}
	}
	return -1
}

// Selector holds everything needed to run one selection.
type Selector struct {
	cat       *Catalog
	choices   map[string]*TableChoice
	Seed      uint64
	selSchema string // "pg_temp" in the app
	Tables    map[string]*selTable
	Order     []string // copied tables, by name
	down, up  []*Edge
	prune     []*Edge
	setNull   []*Edge            // virtual FKs whose orphans are copied with NULL
	ignored   []*Edge            // relationships from copied tables to ignored tables
	fastUp    map[*Edge][]string // up-steps that use carried columns: child column per parent key
	progress  func(string)
	slowLog   func(string) // statements slower than SlowAfter are reported here
}

// SlowAfter is the duration from which a selection statement is logged.
var SlowAfter = 5 * time.Second

// explainAbove: a selection step gets its plan in advance (EXPLAIN before it
// runs, one extra round trip) only when it reads a source table with more rows
// than this; a slow step on a smaller table gets its plan afterwards.
const explainAbove = 100_000

// keyAnalyzeMin: the passes that analyze every key table skip the ones with
// fewer rows; a key table that grows is analyzed once it has doubled and has at
// least this many rows more (see analyzeChanged).
const keyAnalyzeMin = 1000

// planAfterNote marks a plan made after its step (StepTime.Plan).
const planAfterNote = "(plan made after the step: the key tables had changed, it may differ from the plan that ran)\n"

// NewSelector prepares a selection. selSchema is where the key tables live.
func NewSelector(c *Catalog, g *Graph, p *Profile, choices map[string]*TableChoice, seed uint64, selSchema string) (*Selector, error) {
	x := &Selector{cat: c, choices: choices, Seed: seed, selSchema: selSchema, Tables: map[string]*selTable{}, progress: func(string) {}}
	driving := 0
	for _, n := range c.Names {
		ch := choices[n]
		if ch == nil || !ch.Class.CopiesRows() {
			continue // Ignore and Structure only: no rows, no selection
		}
		t := c.Tables[n]
		st := &selTable{Name: n, Class: ch.Class, Percent: ch.Percent,
			Sel: quoteIdent(selSchema) + "." + quoteIdent(fmt.Sprintf("sel_%d", len(x.Order)+1)),
			Src: c.Q(n)}
		if !t.Partitioned {
			// ONLY: rows of legacy inheritance children belong to their own table.
			// (A partitioned table keeps its rows in the partitions: no ONLY.)
			st.Src = "ONLY " + st.Src
		}
		switch {
		case len(t.PK) > 0:
			st.Keys = t.PK
			for _, k := range t.PK {
				st.KeyTypes = append(st.KeyTypes, t.Column(k).Type)
			}
		case t.Partitioned:
			st.Keys, st.KeyTypes, st.ByCtid = []string{"tableoid", "ctid"}, []string{"oid", "tid"}, true
		default:
			st.Keys, st.KeyTypes, st.ByCtid = []string{"ctid"}, []string{"tid"}, true
		}
		if ch.Class == ClassDriving {
			if ch.Percent <= 0 || ch.Percent > 100 {
				return nil, fmt.Errorf("table %s: percentage must be between 0 and 100", n)
			}
			driving++
		}
		x.Tables[n] = st
		x.Order = append(x.Order, n)
	}
	if driving == 0 {
		return nil, errors.New("choose at least one driving table (Tables tab, Class = Driving)")
	}

	copied := func(n string) bool { return x.Tables[n] != nil }
	for _, e := range g.Edges {
		switch {
		case copied(e.Child) && !copied(e.Parent):
			x.ignored = append(x.ignored, e)
			continue
		case !copied(e.Child):
			continue
		}
		x.up = append(x.up, e)
		// Down never adds rows to Full tables (all rows are there), to driving tables
		// (they keep their percentage; only parents that are needed are added) or to
		// parent-only tables (a one-way street: their rows only come as parents).
		ct := x.Tables[e.Child]
		if x.Tables[e.Parent].Class != ClassFull && ct.Class != ClassFull && ct.Class != ClassDriving && ct.Class != ClassParent {
			x.down = append(x.down, e)
		}
		if e.Virtual && e.VFK.Orphans == OrphansLeaveOut {
			x.prune = append(x.prune, e)
		}
		if e.Virtual && e.VFK.Orphans == OrphansSetNull {
			x.setNull = append(x.setNull, e)
		}
	}
	// Real FKs that are not followed are still created in the target, so their
	// parents are needed (unless NOT ENFORCED).
	inGraph := map[*FK]bool{}
	for _, e := range g.Edges {
		if e.FK != nil {
			inGraph[e.FK] = true
		}
	}
	for _, f := range c.FKs {
		if inGraph[f] || !f.Enforced || !c.Internal(f) || !copied(f.Child) {
			continue
		}
		e := &Edge{Name: f.Name, Child: f.Child, ChildCols: f.ChildCols, Parent: f.Parent, ParentCols: f.ParentCols, Required: f.Required, FK: f}
		if copied(f.Parent) {
			x.up = append(x.up, e)
		} else {
			x.ignored = append(x.ignored, e)
		}
	}
	x.fastUp = map[*Edge][]string{}
	for _, e := range x.up {
		cols := x.keyMapping(e)
		if cols == nil || strings.TrimSpace(e.Condition) != "" {
			continue
		}
		x.fastUp[e] = cols
		C := x.Tables[e.Child]
		for _, cc := range cols {
			if C.carryIndex(cc) < 0 {
				C.Carry = append(C.Carry, cc)
				C.CarryTypes = append(C.CarryTypes, c.Tables[e.Child].Column(cc).Type)
			}
		}
	}
	return x, nil
}

// keyMapping returns, for each key column of the parent, the child column that
// holds its value, when the relationship can be matched on the parent's key
// alone: the FK columns are exactly the parent's key, or (for an enforced real
// FK, where PostgreSQL guarantees the rest matches) contain the whole key.
// nil: match on all columns through the parent table.
func (x *Selector) keyMapping(e *Edge) []string {
	P := x.Tables[e.Parent]
	if P.ByCtid || (e.FK != nil && e.FK.Temporal) {
		return nil
	}
	if !sameSet(P.Keys, e.ParentCols) && (e.FK == nil || !e.FK.Enforced) {
		return nil
	}
	out := make([]string, len(P.Keys))
	for i, k := range P.Keys {
		j := -1
		for jj, pc := range e.ParentCols {
			if pc == k {
				j = jj
			}
		}
		if j < 0 {
			return nil
		}
		out[i] = e.ChildCols[j]
	}
	return out
}

func (x *Selector) SetProgress(f func(string)) { x.progress = f }
func (x *Selector) SetSlowLog(f func(string))  { x.slowLog = f }

// ---------------------------------------------------------------- SQL

// CreateStatements creates the (empty) key tables. In the app they run before
// the read-only transaction starts (PostgreSQL allows no CREATE inside it).
func (x *Selector) CreateStatements() []string {
	var out []string
	for _, n := range x.Order {
		t := x.Tables[n]
		var cols, pk []string
		for i, typ := range t.KeyTypes {
			cols = append(cols, fmt.Sprintf("ptb_k%d %s NOT NULL", i+1, typ))
			pk = append(pk, fmt.Sprintf("ptb_k%d", i+1))
		}
		for i, typ := range t.CarryTypes {
			cols = append(cols, fmt.Sprintf("ptb_c%d %s", i+1, typ))
		}
		out = append(out,
			"DROP TABLE IF EXISTS "+t.Sel,
			fmt.Sprintf("CREATE TABLE %s (%s, ptb_via char(1) NOT NULL, ptb_gen integer NOT NULL, PRIMARY KEY (%s))",
				t.Sel, strings.Join(cols, ", "), strings.Join(pk, ", ")),
			fmt.Sprintf("CREATE INDEX ON %s (ptb_gen)", t.Sel))
	}
	return out
}

func (x *Selector) DropStatements() []string {
	var out []string
	for _, n := range x.Order {
		out = append(out, "DROP TABLE IF EXISTS "+x.Tables[n].Sel)
	}
	return out
}

func col(alias, c string) string { return alias + "." + quoteIdent(c) }

// keyCols lists the key columns of t under alias.
func keyCols(t *selTable, alias string) string {
	var out []string
	for _, k := range t.Keys {
		out = append(out, col(alias, k))
	}
	return strings.Join(out, ", ")
}

// insCols are the key table columns filled on insert (keys + carried columns).
func insCols(t *selTable) string {
	out := []string{selCols(t)}
	for i := range t.Carry {
		out = append(out, fmt.Sprintf("ptb_c%d", i+1))
	}
	return strings.Join(out, ", ")
}

// valCols are the matching values from source alias a.
func valCols(t *selTable, a string) string {
	out := []string{keyCols(t, a)}
	for _, c := range t.Carry {
		out = append(out, col(a, c))
	}
	return strings.Join(out, ", ")
}

func selCols(t *selTable) string {
	var out []string
	for i := range t.Keys {
		out = append(out, fmt.Sprintf("ptb_k%d", i+1))
	}
	return strings.Join(out, ", ")
}

// keyMatch joins key table alias s to source alias a.
func keyMatch(t *selTable, s, a string) string {
	var out []string
	for i, k := range t.Keys {
		out = append(out, fmt.Sprintf("%s.ptb_k%d = %s", s, i+1, col(a, k)))
	}
	return strings.Join(out, " AND ")
}

// source returns the child table as a FROM item; with a condition it becomes a
// subquery, so unqualified column names in the condition refer to the child only.
func (x *Selector) source(t *selTable, cond string) string {
	if strings.TrimSpace(cond) == "" {
		return t.Src
	}
	sys := "t.ctid AS ctid, "
	if t.ByCtid && len(t.Keys) == 2 {
		sys = "t.tableoid AS tableoid, t.ctid AS ctid, "
	}
	if !t.ByCtid {
		sys = ""
	}
	return fmt.Sprintf("(SELECT %st.* FROM %s t WHERE %s)", sys, t.Src, cond)
}

// relMatch matches parent alias p to child alias c along e.
// For a temporal (PERIOD) FK the last column matches on overlap.
func relMatch(e *Edge, p, c string) string {
	var out []string
	for i := range e.ChildCols {
		op := "="
		if e.FK != nil && e.FK.Temporal && i == len(e.ChildCols)-1 {
			op = "&&"
		}
		out = append(out, fmt.Sprintf("%s %s %s", col(p, e.ParentCols[i]), op, col(c, e.ChildCols[i])))
	}
	return strings.Join(out, " AND ")
}

func notNull(cols []string, alias string) string {
	var out []string
	for _, c := range cols {
		out = append(out, col(alias, c)+" IS NOT NULL")
	}
	return strings.Join(out, " AND ")
}

// DownSQL adds child rows of the frontier (driving and child rows of generation cur).
func (x *Selector) DownSQL(e *Edge, cur, next int) string {
	P, C := x.Tables[e.Parent], x.Tables[e.Child]
	frontier := fmt.Sprintf("s.ptb_gen = %d AND s.ptb_via IN ('d', 'c')", cur)

	// Fast path: the FK can be matched on the parent's key, so the key table is
	// joined directly (no pass over the parent table).
	var join string
	if km := x.keyMapping(e); km != nil {
		var on []string
		for i, cc := range km {
			on = append(on, fmt.Sprintf("s.ptb_k%d = %s", i+1, col("c", cc)))
		}
		join = fmt.Sprintf("JOIN %s s ON %s AND %s", P.Sel, strings.Join(on, " AND "), frontier)
	} else {
		join = fmt.Sprintf("JOIN %s p ON %s\nJOIN %s s ON %s AND %s", P.Src, relMatch(e, "p", "c"), P.Sel, keyMatch(P, "s", "p"), frontier)
	}
	// No DISTINCT: a child row matches one parent key at most, and ON CONFLICT
	// DO NOTHING skips rows that are already selected (also duplicates within
	// this statement). A DISTINCT over all carried columns made PostgreSQL sort
	// or hash millions of rows for nothing.
	return fmt.Sprintf(`INSERT INTO %s (%s, ptb_via, ptb_gen)
SELECT %s, 'c', %d
FROM %s c
%s
ON CONFLICT DO NOTHING`, C.Sel, insCols(C), valCols(C, "c"), next, x.source(C, e.Condition), join)
}

// UpSQL adds the parent rows that the frontier (rows of generation cur) needs.
// cur < 0: all selected rows (the first up round).
func (x *Selector) UpSQL(e *Edge, cur, next int) string {
	P, C := x.Tables[e.Parent], x.Tables[e.Child]
	where := ""
	if cur >= 0 {
		where = fmt.Sprintf("\nWHERE s.ptb_gen = %d", cur)
	}
	return fmt.Sprintf(`INSERT INTO %s (%s, ptb_via, ptb_gen)
SELECT DISTINCT %s, 'p', %d
FROM %s s
JOIN %s c ON %s
JOIN %s p ON %s%s
ON CONFLICT DO NOTHING`, P.Sel, insCols(P), valCols(P, "p"), next,
		C.Sel, x.source(C, e.Condition), keyMatch(C, "s", "c"),
		P.Src, relMatch(e, "p", "c"), where)
}

// UpFastSQL adds the parents the frontier needs, using the FK values carried in
// the child's key table, so the child's source table is not read again; the
// parent table is joined by its key. Parents that are already selected are
// skipped by ON CONFLICT. (A NOT EXISTS against the key table that is being
// filled can get a nested-loop plan that rereads the growing table for every
// row: quadratic.) cur < 0: all selected rows.
func (x *Selector) UpFastSQL(e *Edge, cur, next int) string {
	P, C := x.Tables[e.Parent], x.Tables[e.Child]
	km := x.fastUp[e]
	var fk, nn, on, pk []string
	for i, cc := range km {
		ref := fmt.Sprintf("s.ptb_c%d", C.carryIndex(cc)+1)
		fk = append(fk, fmt.Sprintf("%s AS f%d", ref, i+1))
		nn = append(nn, ref+" IS NOT NULL")
		on = append(on, fmt.Sprintf("%s = f.f%d", col("p", P.Keys[i]), i+1))
		pk = append(pk, fmt.Sprintf("ptb_k%d", i+1))
	}
	if cur >= 0 {
		nn = append(nn, fmt.Sprintf("s.ptb_gen = %d", cur))
	}
	// The referenced keys minus the keys already selected (EXCEPT: a set
	// operation, so PostgreSQL cannot fall back to a nested loop over millions of
	// rows); only the remaining ones are looked up in the parent table.
	return fmt.Sprintf(`INSERT INTO %s (%s, ptb_via, ptb_gen)
SELECT %s, 'p', %d
FROM (SELECT %s FROM %s s WHERE %s
      EXCEPT
      SELECT %s FROM %s) f
JOIN %s p ON %s
ON CONFLICT DO NOTHING`, P.Sel, insCols(P), valCols(P, "p"), next,
		strings.Join(fk, ", "), C.Sel, strings.Join(nn, " AND "),
		strings.Join(pk, ", "), P.Sel,
		P.Src, strings.Join(on, " AND "))
}

// PruneSQL removes selected child rows whose virtual FK points to nothing.
func (x *Selector) PruneSQL(e *Edge) string {
	P, C := x.Tables[e.Parent], x.Tables[e.Child]
	return fmt.Sprintf(`DELETE FROM %s s
USING %s c
WHERE %s AND %s
  AND NOT EXISTS (SELECT 1 FROM %s p WHERE %s)`, C.Sel, x.source(C, e.Condition), keyMatch(C, "s", "c"),
		notNull(e.ChildCols, "c"), P.Src, relMatch(e, "p", "c"))
}

// DrivingSQL picks n rows of a driving table: ordered by a hash of the key and the
// seed, so the choice does not depend on the physical order of the rows.
func (x *Selector) DrivingSQL(t *selTable, n int64) string {
	return fmt.Sprintf(`INSERT INTO %s (%s, ptb_via, ptb_gen)
SELECT %s, 'd', 0
FROM %s c
ORDER BY hashtextextended(ROW(%s)::text, %d), %s
LIMIT %d
ON CONFLICT DO NOTHING`, t.Sel, insCols(t), valCols(t, "c"), t.Src, keyCols(t, "c"), int64(x.Seed), keyCols(t, "c"), n)
}

func (x *Selector) FullSQL(t *selTable) string {
	return fmt.Sprintf("INSERT INTO %s (%s, ptb_via, ptb_gen)\nSELECT %s, 'f', 0 FROM %s c\nON CONFLICT DO NOTHING",
		t.Sel, insCols(t), valCols(t, "c"), t.Src)
}

// ---------------------------------------------------------------- run

type TableResult struct {
	Name       string
	Class      Class
	Percent    float64
	SourceRows int64 // exact for driving tables, estimate for the others
	Exact      bool
	Full       int64
	Driving    int64
	Child      int64
	Parent     int64
	Pruned     int64
	// per relationship: rows added as children of a parent table ("down") and
	// as parents for a child table ("up"); a row needed twice counts for the
	// first step that added it
	ChildrenOf map[string]int64
	ParentsFor map[string]int64
}

func (r *TableResult) Selected() int64 { return r.Full + r.Driving + r.Child + r.Parent }

// countsText: "orders 1,200 · addresses 284", largest first (at most 5).
func countsText(m map[string]int64) string {
	type kv struct {
		k string
		v int64
	}
	var l []kv
	for k, v := range m {
		l = append(l, kv{k, v})
	}
	sort.Slice(l, func(i, j int) bool {
		if l[i].v != l[j].v {
			return l[i].v > l[j].v
		}
		return l[i].k < l[j].k
	})
	var parts []string
	for i, e := range l {
		if i == 5 {
			parts = append(parts, fmt.Sprintf("%d more", len(l)-5))
			break
		}
		parts = append(parts, e.k+" "+fmtCount(e.v))
	}
	return strings.Join(parts, " · ")
}

type Notice struct {
	Table string
	Msg   string
}

type SelectionResult struct {
	Seed       uint64
	Tables     map[string]*TableResult
	Order      []string
	Ignored    []string // ignored tables
	Structure  []string // Structure only tables (created empty)
	Notices    []Notice
	DownRounds int
	UpRounds   int
	Duration   time.Duration
	Phases     []PhaseTime
	Steps      []StepTime // statements of 1 second or more (for the audit report)
}

// StepTime is one timed statement (selection step, or DDL step of a build).
type StepTime struct {
	Step string        `json:"step"`
	D    time.Duration `json:"duration_ns"`
	Rows int64         `json:"rows,omitempty"`
	Plan string        `json:"plan,omitempty"` // query plan (selection steps of 5 seconds or more)
}

// explainable: only queries get an EXPLAIN (not e.g. ANALYZE). In a
// transaction an error would block all further statements, so anything else is
// never sent to EXPLAIN.
func explainable(sql string) bool {
	f := strings.Fields(sql)
	if len(f) == 0 {
		return false
	}
	switch strings.ToUpper(f[0]) {
	case "INSERT", "SELECT", "WITH", "DELETE", "UPDATE":
		return true
	}
	return false
}

// indentLines puts prefix before every line of s.
func indentLines(s, prefix string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n")
}

// PhaseTime is how long one part of a selection or build took.
type PhaseTime struct {
	Name string        `json:"name"`
	D    time.Duration `json:"duration_ns"`
}

// runPhases: the selection phases (as "selection: ...") followed by the Build
// phases, for "Where the time went" in the detailed log.
func runPhases(res *SelectionResult, rep *BuildReport) []PhaseTime {
	var out []PhaseTime
	if res != nil {
		for _, p := range res.Phases {
			out = append(out, PhaseTime{"selection: " + p.Name, p.D})
		}
	}
	if rep != nil {
		out = append(out, rep.Phases...)
	}
	return out
}

func PhasesText(ps []PhaseTime) string {
	parts := make([]string, len(ps))
	for i, p := range ps {
		parts[i] = p.Name + " " + p.D.Round(time.Millisecond).String()
	}
	return strings.Join(parts, " · ")
}

func (r *SelectionResult) Totals() (selected, source int64) {
	for _, t := range r.Tables {
		selected += t.Selected()
		source += t.SourceRows
	}
	return
}

// noParentNotice: n selected rows of e.Child point to a table that gets no rows
// (Ignore, or Structure only).
func (x *Selector) noParentNotice(e *Edge, n int64) string {
	kind := "foreign key"
	if e.Virtual {
		kind = "virtual foreign key"
	}
	if ch := x.choices[e.Parent]; ch != nil && ch.Class == ClassStructure {
		if e.Virtual {
			return fmt.Sprintf("%s rows point to Structure only table %s (%s %s): copied unchanged, the reference will point to nothing",
				fmtCount(n), e.Parent, kind, e.Name)
		}
		return fmt.Sprintf("%s rows point to Structure only table %s (%s %s): copied unchanged; the foreign key is created NOT VALID (new rows are checked)",
			fmtCount(n), e.Parent, kind, e.Name)
	}
	return fmt.Sprintf("%s rows point to ignored table %s (%s %s): copied unchanged, the reference will point to nothing",
		fmtCount(n), e.Parent, kind, e.Name)
}

// Run fills the key tables (which must exist and be empty) and returns the result.
func (x *Selector) Run(ctx context.Context, db SQLRunner) (*SelectionResult, error) {
	start := time.Now()
	res := &SelectionResult{Seed: x.Seed, Tables: map[string]*TableResult{}, Order: x.Order}
	for _, n := range x.cat.Names {
		if x.Tables[n] == nil {
			if ch := x.choices[n]; ch != nil && ch.Class == ClassStructure {
				res.Structure = append(res.Structure, n)
			} else {
				res.Ignored = append(res.Ignored, n)
			}
		}
	}
	step := ""
	say := func(s string) {
		step = s
		x.progress(s)
	}
	// big: the step reads a source table above explainAbove rows (statistics);
	// only then the plan is asked for in advance (one round trip per step).
	big := false
	reads := func(tables ...string) {
		big = false
		for _, n := range tables {
			if t := x.cat.Tables[n]; t != nil && t.Rows > explainAbove {
				big = true
			}
		}
	}
	explainer, _ := db.(Explainer)
	slow := func(t0 time.Time, rows int64, plan, sql string) {
		d := time.Since(t0)
		if d >= SlowAfter && plan == "" && sql != "" && explainer != nil && explainable(sql) {
			// no plan in advance (small table): ask for it now
			if p, err := explainer.Explain(ctx, sql); err == nil {
				plan = planAfterNote + p
			}
		}
		n := rows
		if n <= 0 {
			n = -1 // counting queries report no rows of their own
		}
		dlog("select", step, d, n, "selection step")
		if d < SlowAfter {
			plan = ""
		}
		if d >= time.Second {
			res.Steps = append(res.Steps, StepTime{Step: step, D: d, Rows: rows, Plan: plan})
		}
		if d >= SlowAfter && x.slowLog != nil {
			msg := fmt.Sprintf("%s: %s (%s rows)", step, d.Round(100*time.Millisecond), fmtCount(rows))
			if p, after := strings.CutPrefix(plan, planAfterNote); after {
				msg += "\n    Plan (made after the step: the key tables had changed, it may differ from the plan that ran):\n" + indentLines(p, "      ")
			} else if plan != "" {
				msg += "\n    Plan (chosen before the step ran):\n" + indentLines(plan, "      ")
			}
			x.slowLog(msg)
		}
	}
	exec := func(sql string) (int64, error) {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		// The plan is asked for first (it is chosen now, before this step changes
		// the key tables) and only kept when the step turns out slow.
		plan := ""
		if big && explainer != nil && explainable(sql) {
			plan, _ = explainer.Explain(ctx, sql)
		}
		t0 := time.Now()
		n, err := db.Exec(ctx, sql)
		if err != nil {
			return 0, fmt.Errorf("%w\nSQL: %s", err, sql)
		}
		slow(t0, n, plan, sql)
		return n, nil
	}
	queryInts := func(sql string) ([]int64, error) {
		t0 := time.Now()
		v, err := db.QueryInts(ctx, sql)
		slow(t0, 0, "", "")
		return v, err
	}
	// rows: current size of each key table (for deciding when to ANALYZE).
	rows, analyzed := map[string]int64{}, map[string]int64{}
	phaseStart := time.Now()
	phase := func(name string) {
		dlog("phase", name, time.Since(phaseStart), -1, "selection phase done")
		res.Phases = append(res.Phases, PhaseTime{name, time.Since(phaseStart)})
		phaseStart = time.Now()
	}

	// 1. full and driving
	for _, n := range x.Order {
		t := x.Tables[n]
		tr := &TableResult{Name: n, Class: t.Class, Percent: t.Percent,
			ChildrenOf: map[string]int64{}, ParentsFor: map[string]int64{},
			SourceRows: x.cat.Tables[n].Rows}
		res.Tables[n] = tr
		switch t.Class {
		case ClassFull:
			say("Selecting all rows of " + n)
			reads(n)
			k, err := exec(x.FullSQL(t))
			if err != nil {
				return nil, err
			}
			rows[n] += k
		case ClassDriving:
			say("Counting rows of " + n)
			v, err := queryInts("SELECT count(*) FROM " + t.Src)
			if err != nil {
				return nil, err
			}
			tr.SourceRows, tr.Exact = v[0], true
			want := int64(math.Ceil(float64(v[0]) * t.Percent / 100))
			say(fmt.Sprintf("Selecting %s%% of %s (%s rows)", fmtPercent(t.Percent), n, fmtCount(want)))
			reads(n)
			k, err := exec(x.DrivingSQL(t, want))
			if err != nil {
				return nil, err
			}
			rows[n] += k
		}
	}

	// Statistics for the key tables, so PostgreSQL plans the joins with real sizes
	// (temporary tables are never analyzed automatically).
	// A key table is analyzed again when it has at least doubled since its last
	// ANALYZE: then PostgreSQL's estimate is badly off (ANALYZE costs time, too).
	analyzeTable := func(n string) error {
		if _, err := exec("ANALYZE " + x.Tables[n].Sel); err != nil {
			return err
		}
		analyzed[n] = rows[n]
		return nil
	}
	analyze := func() error {
		for _, n := range x.Order {
			if rows[n] < keyAnalyzeMin {
				// small or empty: PostgreSQL's own estimate from the table's size
				// is good enough, and an ANALYZE is a round trip (TODO item 4)
				continue
			}
			if err := analyzeTable(n); err != nil {
				return err
			}
		}
		return nil
	}
	analyzeChanged := func(changed map[string]bool) error {
		for _, n := range x.Order {
			if changed[n] && rows[n] >= 2*analyzed[n]+1000 {
				if err := analyzeTable(n); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := analyze(); err != nil {
		return nil, err
	}
	phase("driving + full")

	// 2. down. A relationship is only checked when its parent table got new rows
	// in the previous round (other checks cannot add anything).
	frontier := map[string]bool{}
	for _, n := range x.Order {
		if x.Tables[n].Class == ClassDriving {
			frontier[n] = true
		}
	}
	cur := 0
	for ; cur < maxIterations && len(frontier) > 0; cur++ {
		next := map[string]bool{}
		for _, e := range x.down {
			if !frontier[e.Parent] {
				continue
			}
			say(fmt.Sprintf("Down, round %d: %s → %s", cur+1, e.Parent, e.Child))
			reads(e.Child)
			n, err := exec(x.DownSQL(e, cur, cur+1))
			if err != nil {
				return nil, err
			}
			if n > 0 {
				res.Tables[e.Child].ChildrenOf[e.Parent] += n
				next[e.Child] = true
				rows[e.Child] += n
				// statistics right away when it doubled: the next steps of this
				// round plan with it
				if err := analyzeChanged(map[string]bool{e.Child: true}); err != nil {
					return nil, err
				}
			}
		}
		if err := analyzeChanged(next); err != nil {
			return nil, err
		}
		frontier = next
	}
	res.DownRounds = cur

	phase("down")

	// 3. leave out orphans of virtual FKs
	for _, e := range x.prune {
		say("Leaving out orphans of " + e.Name)
		reads(e.Child, e.Parent)
		n, err := exec(x.PruneSQL(e))
		if err != nil {
			return nil, err
		}
		res.Tables[e.Child].Pruned += n
		rows[e.Child] -= n
	}

	// 4. up. The first round takes all selected rows (no generation filter, so no
	// UPDATE of every row is needed); afterwards a relationship is only checked
	// when its child table got new rows in the previous round.
	if err := analyze(); err != nil {
		return nil, err
	}
	phase("orphans")
	frontier = map[string]bool{}
	for _, n := range x.Order {
		frontier[n] = true
	}
	cur, nextGen, round := -1, upStart+1, 0
	for ; round < maxIterations && len(frontier) > 0; round++ {
		next := map[string]bool{}
		for _, e := range x.up {
			if x.Tables[e.Parent].Class == ClassFull || !frontier[e.Child] {
				continue // Full: all rows are there already
			}
			say(fmt.Sprintf("Up, round %d: %s → %s", round+1, e.Child, e.Parent))
			sql := x.UpSQL(e, cur, nextGen)
			if x.fastUp[e] != nil {
				sql = x.UpFastSQL(e, cur, nextGen)
			}
			reads(e.Parent)
			n, err := exec(sql)
			if err != nil {
				return nil, err
			}
			if n > 0 {
				res.Tables[e.Parent].ParentsFor[e.Child] += n
				next[e.Parent] = true
				rows[e.Parent] += n
				if err := analyzeChanged(map[string]bool{e.Parent: true}); err != nil {
					return nil, err
				}
			}
		}
		if err := analyzeChanged(next); err != nil {
			return nil, err
		}
		frontier = next
		cur, nextGen = nextGen, nextGen+1
	}
	res.UpRounds = round
	phase("up")

	// 5. counts
	for _, n := range x.Order {
		say("Counting selected rows of " + n)
		v, err := queryInts(fmt.Sprintf(`SELECT count(*) FILTER (WHERE ptb_via = 'f'), count(*) FILTER (WHERE ptb_via = 'd'),
       count(*) FILTER (WHERE ptb_via = 'c'), count(*) FILTER (WHERE ptb_via = 'p') FROM %s`, x.Tables[n].Sel))
		if err != nil {
			return nil, err
		}
		tr := res.Tables[n]
		tr.Full, tr.Driving, tr.Child, tr.Parent = v[0], v[1], v[2], v[3]
	}

	phase("counts")

	// 6. notices
	for _, e := range x.ignored {
		C := x.Tables[e.Child]
		v, err := queryInts(fmt.Sprintf("SELECT count(*) FROM %s s JOIN %s c ON %s WHERE %s",
			C.Sel, x.source(C, e.Condition), keyMatch(C, "s", "c"), notNull(e.ChildCols, "c")))
		if err != nil {
			return nil, err
		}
		if v[0] > 0 {
			res.Notices = append(res.Notices, Notice{e.Child, x.noParentNotice(e, v[0])})
		}
	}
	// (first, so the hint leads the notes of its table)
	// A Follow table that passes rows down into a table that a driving table
	// also reaches directly: the rows that come in through it are where the
	// selection grows beyond the driving tables (e.g. orders to an address of
	// another customer). Hint: "Parent only" for that table.
	for _, c := range x.Order {
		ct := res.Tables[c]
		direct := false
		for p := range ct.ChildrenOf {
			if x.Tables[p] != nil && x.Tables[p].Class == ClassDriving {
				direct = true
			}
		}
		if !direct {
			continue
		}
		for p, k := range ct.ChildrenOf {
			if pt := x.Tables[p]; pt != nil && pt.Class == ClassFollow && p != c {
				res.Notices = append(res.Notices, Notice{p, fmt.Sprintf(
					"%s rows of %s came in through %s, not through a driving table: consider \"Parent only\" for %s",
					fmtCount(k), c, p, p)})
			}
		}
	}
	for _, n := range x.Order {
		tr := res.Tables[n]
		if tr.Selected() == 0 && tr.SourceRows != 0 {
			res.Notices = append(res.Notices, Notice{n, "no rows selected: no selected row refers to it and it is not reached from a driving table"})
		}
		if tr.Pruned > 0 {
			res.Notices = append(res.Notices, Notice{n, fmtCount(tr.Pruned) + " orphan rows left out (virtual foreign key)"})
		}
		if tr.Class == ClassParent && tr.Selected() > 0 {
			res.Notices = append(res.Notices, Notice{n, fmt.Sprintf("parent only, %s rows as parents of selected rows; children not followed",
				fmtCount(tr.Selected()))})
		}
		if tr.Class == ClassDriving && tr.Child+tr.Parent > 0 {
			msg := fmt.Sprintf("%s%% chosen + %s rows needed by other selected rows", fmtPercent(tr.Percent), fmtCount(tr.Child+tr.Parent))
			if by := countsText(tr.ParentsFor); by != "" {
				msg += ": " + by
			}
			res.Notices = append(res.Notices, Notice{n, msg})
		} else {
			// where the rows came from, when more than one relationship brought them
			if len(tr.ChildrenOf) > 1 {
				res.Notices = append(res.Notices, Notice{n, "children of: " + countsText(tr.ChildrenOf)})
			}
			if len(tr.ParentsFor) > 1 {
				res.Notices = append(res.Notices, Notice{n, "parents for: " + countsText(tr.ParentsFor)})
			}
		}
	}
	sort.SliceStable(res.Notices, func(i, j int) bool { return res.Notices[i].Table < res.Notices[j].Table })
	res.Duration = time.Since(start)
	return res, nil
}

// ---------------------------------------------------------------- copy

// CopyColumns are the columns whose values are copied. Generated columns (stored
// and virtual) are left out: the target computes them.
func (x *Selector) CopyColumns(table string) []string {
	var out []string
	for _, c := range x.cat.Tables[table].Columns {
		if c.Generated == "" {
			out = append(out, c.Name)
		}
	}
	return out
}

// orphanCond is true for a child row whose virtual FK points to nothing.
func (x *Selector) orphanCond(e *Edge) string {
	cond := notNull(e.ChildCols, "c") + fmt.Sprintf(" AND NOT EXISTS (SELECT 1 FROM %s p WHERE %s)",
		x.Tables[e.Parent].Src, relMatch(e, "p", "c"))
	if c := strings.TrimSpace(e.Condition); c != "" {
		cond = "(" + c + ") AND " + cond
	}
	return cond
}

// CopySelectSQL returns the SELECT that produces the selected rows of a table for
// COPY. Every column goes through the transformer (masking hook); orphans of
// virtual FKs with "set NULL" get NULL in their FK columns.
func (x *Selector) CopySelectSQL(table string, tr Transformer) string {
	t := x.Tables[table]
	var exprs []string
	for _, name := range x.CopyColumns(table) {
		e := col("c", name)
		for _, edge := range x.setNull {
			if edge.Child == table && contains(edge.ChildCols, name) {
				e = fmt.Sprintf("CASE WHEN %s THEN NULL ELSE %s END", x.orphanCond(edge), e)
			}
		}
		if tr != nil {
			e = tr.ColumnExpr(table, name, e)
		}
		exprs = append(exprs, e)
	}
	extra := ""
	if tr != nil {
		extra = tr.FromExtra(table)
	}
	return fmt.Sprintf("SELECT %s\nFROM %s c\nJOIN %s s ON %s%s", strings.Join(exprs, ", "), t.Src, t.Sel, keyMatch(t, "s", "c"), extra)
}

// CopyInSQL is the COPY statement on the target side; table is the quoted,
// schema-qualified target table.
func CopyInSQL(table string, cols []string) string {
	q := make([]string, len(cols))
	for i, c := range cols {
		q[i] = quoteIdent(c)
	}
	return fmt.Sprintf("COPY %s (%s) FROM STDIN", table, strings.Join(q, ", "))
}
