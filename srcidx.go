package main

import (
	"context"
	"fmt"
	"hash/fnv"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Temporary source indexes (TODO item 3, version 1.4.0).
//
// Only what helps pgTestBuilder's own run: the selection follows each
// relationship "down" from the selected parent rows to their children, which
// is a lookup on the child table by its foreign-key columns. PostgreSQL does not
// index foreign-key columns by itself, so on a large child table every round is
// a full scan. An index that starts with those columns makes it a lookup.
// Everything else the selection and the copy do goes through primary keys or
// unique keys, which are indexed already. Nothing is proposed for the
// application's own sake.
//
// The indexes are only created after the user (or --source-indexes create)
// approves them, with CREATE INDEX CONCURRENTLY (no write locks), named
// nibptb_..., and dropped again with DROP INDEX CONCURRENTLY. They are never
// copied to the target (see ddl_sql.go).

const (
	srcIdxPrefix  = "nibptb_"
	srcIdxMinRows = 10_000 // smaller tables: a full scan is fast enough
	// srcIdxMaxShare: an index is only proposed when a "down" step reads less
	// than this share of the child table. With more, PostgreSQL reads the whole
	// table with a hash join anyway and leaves the index unused (measured on a
	// 10-million-row schema at 10%: 2 million parent keys, index not used).
	srcIdxMaxShare = 0.02
)

// SourceIndex is one proposed (or created) temporary index.
type SourceIndex struct {
	Table   string        // catalog name
	Schema  string        // source schema
	Rel     string        // table name in its schema
	Columns []string      // the foreign-key columns, in order
	Rows    int64         // statistics
	Via     []string      // the relationships that use it, e.g. "orders → customers"
	Name    string        // nibptb_...
	CanMake bool          // the login may create it (owns the table)
	Exists  bool          // a nibptb_ index with this name is on the source now
	Share   float64       // the smallest share of the child table its "down" steps read
	Exact   bool          // Share comes from the last Calculate (else: estimated from the classes)
	Saved   time.Duration // time of its "down" steps in the last Calculate (steps of 1 s or more)
	Created time.Duration
	src     ConnSettings // where it was created (to drop it there, also after another source was chosen)
}

// SQL is the CREATE statement (outside a transaction).
func (s *SourceIndex) SQL() string {
	q := make([]string, len(s.Columns))
	for i, c := range s.Columns {
		q[i] = quoteIdent(c)
	}
	return fmt.Sprintf("CREATE INDEX CONCURRENTLY IF NOT EXISTS %s ON %s.%s (%s)",
		quoteIdent(s.Name), quoteIdent(s.Schema), quoteIdent(s.Rel), strings.Join(q, ", "))
}

// DropSQL removes it again.
func (s *SourceIndex) DropSQL() string {
	return fmt.Sprintf("DROP INDEX CONCURRENTLY IF EXISTS %s.%s", quoteIdent(s.Schema), quoteIdent(s.Name))
}

// Label: "orders (customer_id)".
func (s *SourceIndex) Label() string { return s.Table + " (" + strings.Join(s.Columns, ", ") + ")" }

// srcIdxName: nibptb_<table>_<columns>, at most 63 characters (a hash keeps it unique).
func srcIdxName(rel string, cols []string) string {
	n := srcIdxPrefix + rel + "_" + strings.Join(cols, "_")
	if len(n) <= maxIdentLen {
		return n
	}
	h := fnv.New32a()
	h.Write([]byte(n))
	return fmt.Sprintf("%s_%08x", n[:maxIdentLen-9], h.Sum32())
}

// SourceIndexReport is what the source says about the proposals.
type SourceIndexReport struct {
	Proposals []*SourceIndex // missing and helpful
	Standby   bool           // the source is a standby: nothing can be created
	Leftovers []*SourceIndex // nibptb_ indexes already on the source (ours, or left by a crash)
}

// CanCreate: how many proposals the login may create.
func (r *SourceIndexReport) CanCreate() int {
	n := 0
	for _, p := range r.Proposals {
		if p.CanMake && !r.Standby {
			n++
		}
	}
	return n
}

// existingIndexSQL: per table in the source schemas the leading key columns of
// every valid, non-partial btree index (expression columns as NULL), whether it
// is one of ours (nibptb_) and whether the login owns the table.
const existingIndexSQL = `
SELECT n.nspname::text, c.relname::text, ic.relname::text, i.indisvalid,
       array_agg(a.attname::text ORDER BY k.ord) AS cols,
       pg_has_role(c.relowner, 'USAGE') AS owner
FROM pg_index i
JOIN pg_class ic ON ic.oid = i.indexrelid
JOIN pg_class c ON c.oid = i.indrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
JOIN pg_am am ON am.oid = ic.relam
CROSS JOIN LATERAL unnest(i.indkey::int2[]) WITH ORDINALITY AS k(attnum, ord)
LEFT JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = k.attnum
WHERE n.nspname = ANY($1) AND am.amname = 'btree' AND i.indpred IS NULL AND k.ord <= i.indnkeyatts
GROUP BY n.nspname, c.relname, ic.relname, i.indisvalid, c.relowner`

// tableOwnerSQL: whether the login may create indexes on these tables (owner).
const tableOwnerSQL = `
SELECT n.nspname::text, c.relname::text, pg_has_role(c.relowner, 'USAGE')
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = ANY($1) AND c.relkind = 'r'`

// FindSourceIndexes works out which temporary indexes would help the selection
// x and checks them against the source (read only).
//
// last is the result of the previous Calculate (nil: none yet); it gives the
// share of each child table that a "down" step reads, and the time those steps
// took. Without it the share is estimated from the classes (see stepShare).
func FindSourceIndexes(ctx context.Context, conn *pgx.Conn, cat *Catalog, x *Selector, last *SelectionResult) (*SourceIndexReport, error) {
	rep := &SourceIndexReport{}
	if err := conn.QueryRow(ctx, "SELECT pg_is_in_recovery()").Scan(&rep.Standby); err != nil {
		return nil, err
	}
	schemas := cat.SchemaList()
	type key struct{ schema, rel string }
	existing := map[key][][]string{} // leading columns of the valid indexes (not ours)
	rows, err := conn.Query(ctx, existingIndexSQL, schemas)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var sch, rel, name string
		var valid, owner bool
		var cols []*string
		if err := rows.Scan(&sch, &rel, &name, &valid, &cols, &owner); err != nil {
			rows.Close()
			return nil, err
		}
		lead := make([]string, 0, len(cols))
		for _, c := range cols {
			if c == nil {
				break // an expression: the columns after it do not count as leading
			}
			lead = append(lead, *c)
		}
		if strings.HasPrefix(name, srcIdxPrefix) {
			rep.Leftovers = append(rep.Leftovers, &SourceIndex{Schema: sch, Rel: rel, Name: name, Columns: lead, CanMake: owner})
			continue
		}
		if valid {
			existing[key{sch, rel}] = append(existing[key{sch, rel}], lead)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	owns := map[key]bool{}
	rows, err = conn.Query(ctx, tableOwnerSQL, schemas)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var sch, rel string
		var own bool
		if err := rows.Scan(&sch, &rel, &own); err != nil {
			rows.Close()
			return nil, err
		}
		owns[key{sch, rel}] = own
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	byName := map[string]*SourceIndex{}
	for _, e := range x.down {
		t := cat.Tables[e.Child]
		if t == nil || t.Partitioned || t.Rows <= srcIdxMinRows || len(e.ChildCols) == 0 {
			continue // small: a scan is fast; partitioned: CONCURRENTLY is not possible
		}
		if covered(existing[key{t.Schema, t.Rel}], e.ChildCols) {
			continue
		}
		share, exact := stepShare(x, last, e.Parent)
		if share >= srcIdxMaxShare {
			continue // PostgreSQL would read the whole table anyway: not proposed
		}
		saved := stepTime(last, e.Parent, e.Child)
		name := srcIdxName(t.Rel, e.ChildCols)
		via := e.Child + " → " + e.Parent
		if p := byName[t.Schema+"."+name]; p != nil {
			if !contains(p.Via, via) {
				p.Via = append(p.Via, via)
				p.Saved += saved
			}
			if share < p.Share {
				p.Share, p.Exact = share, exact
			}
			continue
		}
		p := &SourceIndex{Table: e.Child, Schema: t.Schema, Rel: t.Rel, Columns: append([]string(nil), e.ChildCols...),
			Rows: t.Rows, Via: []string{via}, Name: name, CanMake: owns[key{t.Schema, t.Rel}],
			Share: share, Exact: exact, Saved: saved}
		byName[t.Schema+"."+name] = p
		rep.Proposals = append(rep.Proposals, p)
	}
	there := map[string]bool{}
	for _, l := range rep.Leftovers {
		there[l.Schema+"."+l.Name] = true
	}
	for _, p := range rep.Proposals {
		p.Exists = there[p.Schema+"."+p.Name]
	}
	sort.Slice(rep.Proposals, func(i, j int) bool { return rep.Proposals[i].Rows > rep.Proposals[j].Rows })
	return rep, nil
}

// stepShare: the share of the child table a "down" step from parent reads,
// about the share of the parent table that is selected. From the last
// Calculate when there is one (exact); else estimated from the classes: a
// driving table its percentage, a full table everything, a follow table the
// highest driving percentage (the cautious choice: it is not known yet).
func stepShare(x *Selector, last *SelectionResult, parent string) (share float64, exact bool) {
	if last != nil {
		if r := last.Tables[parent]; r != nil && r.SourceRows > 0 {
			return float64(r.Selected()) / float64(r.SourceRows), true
		}
	}
	t := x.Tables[parent]
	if t == nil {
		return 1, false
	}
	switch t.Class {
	case ClassFull:
		return 1, false
	case ClassDriving:
		return t.Percent / 100, false
	}
	highest := 0.0
	for _, o := range x.Tables {
		if o.Class == ClassDriving {
			highest = max(highest, o.Percent)
		}
	}
	if highest == 0 {
		return 1, false
	}
	return highest / 100, false
}

// stepTime: the time of the "down" steps parent → child in the last Calculate
// (the selection keeps the steps of 1 second or more).
func stepTime(last *SelectionResult, parent, child string) time.Duration {
	if last == nil {
		return 0
	}
	var d time.Duration
	suffix := ": " + parent + " → " + child
	for _, st := range last.Steps {
		if strings.HasPrefix(st.Step, "Down, round ") && strings.HasSuffix(st.Step, suffix) {
			d += st.D
		}
	}
	return d
}

// ShareText: "reads ~0.4%" (estimated: "reads ~1% (estimate)").
func (s *SourceIndex) ShareText() string {
	pct := 100 * s.Share
	var v string
	switch {
	case pct < 0.1:
		v = "<0.1%"
	case pct < 1:
		v = fmt.Sprintf("~%.1f%%", pct)
	default:
		v = fmt.Sprintf("~%.0f%%", pct)
	}
	if !s.Exact {
		return "reads " + v + " (estimate)"
	}
	return "reads " + v
}

// covered: one of the indexes starts with exactly these columns (in any order).
func covered(indexes [][]string, cols []string) bool {
	want := map[string]bool{}
	for _, c := range cols {
		want[c] = true
	}
	for _, lead := range indexes {
		if len(lead) < len(cols) {
			continue
		}
		ok := true
		for _, c := range lead[:len(cols)] {
			if !want[c] {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// CreateSourceIndexes creates the indexes one by one on their own connection
// (CONCURRENTLY cannot run in a transaction). It stops at the first error and
// drops an index left invalid by it; created lists what exists now.
func CreateSourceIndexes(ctx context.Context, src ConnSettings, list []*SourceIndex, progress func(i int, s *SourceIndex)) (created []*SourceIndex, err error) {
	if len(list) == 0 {
		return nil, nil
	}
	conn, err := connect(ctx, src)
	if err != nil {
		return nil, err
	}
	defer conn.Close(context.Background())
	for i, s := range list {
		if progress != nil {
			progress(i, s)
		}
		t0 := time.Now()
		_, err := conn.Exec(ctx, s.SQL())
		s.Created = time.Since(t0)
		s.src = src
		if err != nil {
			// a failed CONCURRENTLY build leaves an invalid index behind: remove it
			conn.Exec(context.Background(), s.DropSQL())
			dlog("source index", s.Name, s.Created, -1, "failed: "+err.Error())
			return created, fmt.Errorf("creating %s on %s: %w", s.Name, s.Label(), err)
		}
		dlog("source index", s.Name, s.Created, s.Rows, "created on "+s.Label())
		created = append(created, s)
	}
	return created, nil
}

// DropSourceIndexes drops them (also after a cancel: a fresh context). It goes
// on after an error and returns the first one.
func DropSourceIndexes(src ConnSettings, list []*SourceIndex) error {
	if len(list) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	conn, err := connect(ctx, src)
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())
	var first error
	for _, s := range list {
		t0 := time.Now()
		if _, err := conn.Exec(ctx, s.DropSQL()); err != nil {
			dlog("source index", s.Name, time.Since(t0), -1, "drop failed: "+err.Error())
			if first == nil {
				first = fmt.Errorf("dropping %s.%s: %w", s.Schema, s.Name, err)
			}
			continue
		}
		dlog("source index", s.Name, time.Since(t0), -1, "dropped")
	}
	return first
}

// LeftoverSourceIndexes lists the nibptb_ indexes in the schemas.
func LeftoverSourceIndexes(ctx context.Context, conn *pgx.Conn, schemas []string) ([]*SourceIndex, error) {
	rows, err := conn.Query(ctx, `
SELECT n.nspname::text, c.relname::text, ic.relname::text
FROM pg_index i
JOIN pg_class ic ON ic.oid = i.indexrelid
JOIN pg_class c ON c.oid = i.indrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = ANY($1) AND ic.relname LIKE 'nibptb\_%'
ORDER BY 1, 2, 3`, schemas)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*SourceIndex
	for rows.Next() {
		s := &SourceIndex{}
		if err := rows.Scan(&s.Schema, &s.Rel, &s.Name); err != nil {
			return nil, err
		}
		s.Table = s.Rel
		out = append(out, s)
	}
	return out, rows.Err()
}

// SourceIndexSQL: the statements for the DBA (Copy SQL, advice in the log).
func SourceIndexSQL(list []*SourceIndex) string {
	var b strings.Builder
	b.WriteString("-- Temporary indexes that speed up pgTestBuilder's selection (lookups of child rows by foreign key).\n")
	b.WriteString("-- Create them before the run and drop them afterwards (both without write locks):\n")
	for _, s := range list {
		fmt.Fprintf(&b, "%s;  -- %s rows, %s\n", s.SQL(), fmtCount(s.Rows), strings.Join(s.Via, ", "))
	}
	b.WriteString("-- afterwards:\n")
	for _, s := range list {
		b.WriteString(s.DropSQL() + ";\n")
	}
	return b.String()
}

// SourceIndexAudit: the audit report row "Temporary source indexes".
func SourceIndexAudit(list []*SourceIndex) string {
	if len(list) == 0 {
		return "none"
	}
	names := make([]string, len(list))
	for i, s := range list {
		names[i] = s.Name + " on " + s.Label()
	}
	return fmt.Sprintf("%d created on the source for this run (CREATE INDEX CONCURRENTLY) and dropped after it: %s",
		len(list), strings.Join(names, ", "))
}
