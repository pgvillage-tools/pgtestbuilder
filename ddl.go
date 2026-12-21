package main

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// JSONQuerier runs a query and returns its rows as a JSON array. The connection
// must have search_path set to the source schema.
type JSONQuerier interface {
	QueryJSON(ctx context.Context, sql string) ([]byte, error)
}

// Step is one DDL statement of the target build.
type Step struct {
	Kind     string
	Name     string
	SQL      string
	Skip     string   // when set, a failure is a warning (e.g. depends on an ignored table)
	Tolerate []string // SQLSTATEs that turn a failure into a warning (e.g. unknown role)
}

// StructurePlan is everything needed to rebuild the target schema(s).
type StructurePlan struct {
	Src, Tgt, Owner string       // with several schemas: the names separated by ", "
	Pairs           []SchemaPair // source -> target schema, one per schema
	Pre             []Step       // before the data: types, functions, sequences, tables
	Post            []Step       // after the data: keys, indexes, foreign keys, views, triggers, ...
	Final           []Step       // comments, grants, sequence values, refresh
	Owners          []Step       // ALTER ... OWNER TO: last (after ANALYZE)
	Tables          []TableRef   // created tables (no partitions), for ANALYZE
	Warnings        []string
	Review          []string // 1.5.0 (BUG-003): definitions to review (source schema still mentioned, dynamic SQL)
	Rewrites        []string // 1.5.1: definitions whose meaning pgTestBuilder changed ('src'::regnamespace -> target)
	Counts          map[string]int
	External        []string // for Script only: objects in other schemas the DROP would remove (from the target check)
}

// SchemaPair is a source schema and the target schema it is rebuilt as.
type SchemaPair struct{ Src, Tgt string }

// TableRef is a table in a target schema.
type TableRef struct{ Schema, Name string }

func (t TableRef) String() string { return quoteIdent(t.Schema) + "." + quoteIdent(t.Name) }

// TargetSchema returns the target schema of a source schema ("" if unknown).
func (p *StructurePlan) TargetSchema(src string) string {
	for _, sp := range p.Pairs {
		if sp.Src == src {
			return sp.Tgt
		}
	}
	return ""
}

// TargetTable is the quoted, qualified target name of a catalog table.
func (p *StructurePlan) TargetTable(cat *Catalog, table string) string {
	s, rel := cat.SchemaOf(table)
	return quoteIdent(p.TargetSchema(s)) + "." + quoteIdent(rel)
}

// TargetSchemas lists the target schemas.
func (p *StructurePlan) TargetSchemas() []string {
	out := make([]string, len(p.Pairs))
	for i, sp := range p.Pairs {
		out[i] = sp.Tgt
	}
	return out
}

// MergePlans joins the plans of several schemas: all structure first, then the
// data, then all keys (FKs between the schemas need the tables of both).
func MergePlans(ps []*StructurePlan) *StructurePlan {
	if len(ps) == 1 {
		return ps[0]
	}
	m := &StructurePlan{Owner: ps[0].Owner, Counts: map[string]int{}}
	var srcs, tgts []string
	for _, p := range ps {
		srcs, tgts = append(srcs, p.Src), append(tgts, p.Tgt)
		m.Pairs = append(m.Pairs, p.Pairs...)
		m.Pre = append(m.Pre, p.Pre...)
		m.Post = append(m.Post, p.Post...)
		m.Final = append(m.Final, p.Final...)
		m.Owners = append(m.Owners, p.Owners...)
		m.Tables = append(m.Tables, p.Tables...)
		for _, w := range p.Warnings {
			m.Warnings = append(m.Warnings, p.Src+": "+w)
		}
		m.Review = append(m.Review, p.Review...)
		m.Rewrites = append(m.Rewrites, p.Rewrites...)
		for k, v := range p.Counts {
			m.Counts[k] += v
		}
	}
	m.Src, m.Tgt = joinSchemas(srcs), joinSchemas(tgts)
	return m
}

// The data load (stage 5) runs between Pre and Post.

func quoteLiteral(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func textArray(list []string) string {
	if len(list) == 0 {
		return "ARRAY[]::text[]"
	}
	q := make([]string, len(list))
	for i, s := range list {
		q[i] = quoteLiteral(s)
	}
	return "ARRAY[" + strings.Join(q, ", ") + "]::text[]"
}

// ---------------------------------------------------------------- rows

type rEnum struct {
	OID    int64
	Name   string
	Labels []string
}
type rCheck struct{ Name, Def string }
type rDomain struct {
	OID       int64
	Name      string
	Base      string
	NotNull   bool `json:"not_null"`
	Def       *string
	Collation *string
	Checks    []rCheck
}
type rAttr struct {
	Name, Type string
	Collation  *string
}
type rComposite struct {
	OID   int64
	Name  string
	Attrs []rAttr
}
type rRange struct {
	OID                int64
	Name, Subtype      string
	Opclass, Collation *string
	Subdiff, Canonical *string
	Multirange         string
}
type rFunction struct {
	OID     int64
	Name    string
	Kind    string
	Args    string
	Def     *string
	SQLBody bool `json:"sql_body"`
}
type rOwned struct{ Table, Column string }
type rSeqOpts struct {
	Name                        string
	Start, Inc, Min, Max, Cache int64
	Cycle                       bool
}
type rSequence struct {
	OID      int64
	Name     string
	Type     string
	Start    int64
	Inc      int64
	Min      int64
	Max      int64
	Cache    int64
	Cycle    bool
	Unlogged bool
	OwnedBy  *rOwned `json:"owned_by"`
}
type rSeqValue struct {
	Name      string
	LastValue int64 `json:"last_value"`
}
type rTable struct {
	OID         int64
	Name        string
	Kind        string
	Persistence string
	IsPartition bool    `json:"is_partition"`
	PartKey     *string `json:"partkey"`
	PartitionOf *string `json:"partition_of"`
	Bound       *string
	Inherits    []string
	Options     []string
	RLS         bool `json:"rls"`
	ForceRLS    bool `json:"force_rls"`
}
type rColumn struct {
	TableName   string `json:"table_name"`
	Name        string
	Type        string
	NotNull     bool `json:"not_null"`
	Identity    string
	Generated   string
	IsLocal     bool `json:"is_local"`
	Def         *string
	Collation   *string
	IdentitySeq *rSeqOpts `json:"identity_seq"`
}
type rNotNull struct {
	TableName string `json:"table_name"`
	Name      string
	Column    string
}
type rConstraint struct {
	OID       int64
	TableName string `json:"table_name"`
	Name      string
	Type      string
	Def       string
	RefSchema *string `json:"ref_schema"`
	RefTable  *string `json:"ref_table"`
}
type rIndex struct {
	Name      string
	TableName string `json:"table_name"`
	TableKind string `json:"table_kind"`
	Def       string
}
type rView struct {
	OID     int64
	Name    string
	Kind    string
	Def     string
	Options []string
}
type rViewDep struct{ View, Uses string }
type rTrigger struct {
	Name      string
	TableName string `json:"table_name"`
	Def       string
	Enabled   string
}
type rRule struct {
	Name      string
	TableName string `json:"table_name"`
	Def       string
}
type rPolicy struct {
	Name       string
	TableName  string `json:"table_name"`
	Permissive bool
	Cmd        string
	Roles      []string
	Qual       *string
	WithCheck  *string `json:"with_check"`
}
type rStatistic struct {
	Name      string
	TableName string `json:"table_name"`
	Def       string
}
type rComment struct {
	Kind    string
	Rel     string
	Sub     *string
	Args    *string
	Comment string
}
type rGrant struct {
	Kind      string
	Obj       string
	Sub       *string
	Args      *string
	Grantee   string
	Known     bool
	Priv      string
	Grantable bool
	IsOwner   bool `json:"is_owner"`
}
type rUnsupported struct {
	Kind string
	N    int
}
type rDep struct {
	Catalog string
	OID     int64
}
type rSchemaInfo struct{ Comment *string }

// ---------------------------------------------------------------- generator

type planner struct {
	ctx         context.Context
	q           JSONQuerier
	src, tgt    string
	ignored     map[string]bool
	ignoredList []string
	others      map[string]string          // the other selected source schemas -> their target
	othersIgn   map[string]map[string]bool // their ignored tables
	structOnly  map[string]bool            // Structure only tables (created without rows)
	othersStr   map[string]map[string]bool // their Structure only tables
	err         error
	p           *StructurePlan
}

func (pl *planner) load(sql string, out any) {
	if pl.err != nil {
		return
	}
	sql = strings.ReplaceAll(sql, "$S", quoteLiteral(pl.src))
	sql = strings.ReplaceAll(sql, "$IGNORED", textArray(pl.ignoredList))
	b, err := pl.q.QueryJSON(pl.ctx, sql)
	if err != nil {
		pl.err = fmt.Errorf("%w\nSQL: %s", err, firstLine(strings.TrimSpace(sql)))
		return
	}
	if err := json.Unmarshal(b, out); err != nil {
		pl.err = err
	}
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}

// toStructureOnly: a foreign key of child (a table with rows) points to a
// Structure only table of this or another selected schema.
func (pl *planner) toStructureOnly(child string, refSchema, refTable *string) bool {
	if pl.structOnly[child] || refSchema == nil || refTable == nil {
		return false // a Structure only child has no rows: nothing to check
	}
	if *refSchema == pl.src {
		return pl.structOnly[*refTable]
	}
	return pl.othersStr[*refSchema][*refTable]
}

// notValidSkip marks the foreign keys that point to a Structure only table.
const notValidSkip = "points to a Structure only table; created NOT VALID"

// NotValidAudit: the audit report row "Foreign keys NOT VALID": the foreign
// keys created NOT VALID because they point to a Structure only table, and
// those that failed (a warning of the Build, e.g. a partitioned table before
// PostgreSQL 18). "none" when there are none.
func NotValidAudit(plan *StructurePlan, rep *BuildReport) string {
	if plan == nil {
		return "none"
	}
	var made, failed []string
	for _, st := range plan.Post {
		if st.Skip != notValidSkip {
			continue
		}
		lost := false
		if rep != nil {
			for _, w := range rep.Warnings {
				if strings.HasPrefix(w, st.Kind+" "+st.Name+" skipped") {
					lost = true
				}
			}
		}
		if lost {
			failed = append(failed, st.Name)
		} else {
			made = append(made, st.Name)
		}
	}
	if len(made)+len(failed) == 0 {
		return "none"
	}
	var parts []string
	if len(made) > 0 {
		parts = append(parts, fmt.Sprintf("%d created NOT VALID (they point to Structure only tables; the copied rows are not checked, new rows are): %s",
			len(made), strings.Join(made, ", ")))
	}
	if len(failed) > 0 {
		parts = append(parts, fmt.Sprintf("%d could not be created NOT VALID and are missing: %s", len(failed), strings.Join(failed, ", ")))
	}
	return strings.Join(parts, "; ")
}

// notValidFK adds NOT VALID to an ADD CONSTRAINT ... FOREIGN KEY statement,
// unless the definition already has it or is NOT ENFORCED (PostgreSQL 18: such a
// key is never checked, NOT VALID does not apply).
func notValidFK(sql, def string) string {
	d := strings.ToUpper(def)
	if strings.Contains(d, "NOT VALID") || strings.Contains(d, "NOT ENFORCED") {
		return sql
	}
	return sql + " NOT VALID"
}

// T returns the qualified target name of an object.
func (pl *planner) T(name string) string { return quoteIdent(pl.tgt) + "." + quoteIdent(name) }

func (pl *planner) add(list *[]Step, kind, name, sql string) *Step {
	*list = append(*list, Step{Kind: kind, Name: name, SQL: sql})
	pl.p.Counts[kind]++
	return &(*list)[len(*list)-1]
}

// BuildStructurePlan reads the source schema and generates the DDL for the target.
// ignored are the tables that are not copied; owner gets all objects.
func BuildStructurePlan(ctx context.Context, q JSONQuerier, src, tgt, owner string, ignored []string, version int) (*StructurePlan, error) {
	return BuildStructurePlanMulti(ctx, q, src, tgt, owner, ignored, version, nil, nil, nil)
}

// BuildStructurePlanMulti is BuildStructurePlan for one schema of a set:
// schemaMap gives the target of every selected source schema and ignoredBy
// their ignored tables, so references to the other schemas (foreign keys,
// views, defaults, function bodies) point to their targets. structBy gives the
// Structure only tables per schema: they are created without rows, and the
// foreign keys that point to them from tables with rows are created NOT VALID.
func BuildStructurePlanMulti(ctx context.Context, q JSONQuerier, src, tgt, owner string, ignored []string, version int,
	schemaMap map[string]string, ignoredBy, structBy map[string][]string) (*StructurePlan, error) {
	pl := &planner{ctx: ctx, q: q, src: src, tgt: tgt, ignored: map[string]bool{}, ignoredList: ignored,
		others: map[string]string{}, othersIgn: map[string]map[string]bool{},
		structOnly: map[string]bool{}, othersStr: map[string]map[string]bool{},
		p: &StructurePlan{Src: src, Tgt: tgt, Owner: owner, Pairs: []SchemaPair{{src, tgt}}, Counts: map[string]int{}}}
	for s, t := range schemaMap {
		if s == src {
			continue
		}
		pl.others[s] = t
		pl.othersIgn[s] = map[string]bool{}
		for _, n := range ignoredBy[s] {
			pl.othersIgn[s][n] = true
		}
		pl.othersStr[s] = map[string]bool{}
		for _, n := range structBy[s] {
			pl.othersStr[s][n] = true
		}
	}
	for _, n := range structBy[src] {
		pl.structOnly[n] = true
	}
	for _, n := range ignored {
		pl.ignored[n] = true
	}
	p := pl.p

	var (
		enums      []rEnum
		domains    []rDomain
		composites []rComposite
		ranges     []rRange
		functions  []rFunction
		sequences  []rSequence
		seqValues  []rSeqValue
		tables     []rTable
		columns    []rColumn
		notNulls   []rNotNull
		cons       []rConstraint
		indexes    []rIndex
		views      []rView
		viewDeps   []rViewDep
		triggers   []rTrigger
		rules      []rRule
		policies   []rPolicy
		stats      []rStatistic
		comments   []rComment
		grants     []rGrant
		unsup      []rUnsupported
		deps       []rDep
		schemaInfo []rSchemaInfo
	)
	Q := ddlQueries
	pl.load(Q.Enums, &enums)
	pl.load(Q.Domains, &domains)
	pl.load(Q.Composites, &composites)
	pl.load(Q.Ranges, &ranges)
	pl.load(Q.Functions, &functions)
	pl.load(Q.Sequences, &sequences)
	pl.load(Q.SeqValues, &seqValues)
	pl.load(Q.Tables, &tables)
	pl.load(Q.Columns, &columns)
	if version >= 180000 {
		pl.load(Q.NotNulls, &notNulls)
	}
	pl.load(Q.Constraints, &cons)
	pl.load(Q.Indexes, &indexes)
	pl.load(Q.Views, &views)
	pl.load(Q.ViewDeps, &viewDeps)
	pl.load(Q.Triggers, &triggers)
	pl.load(Q.Rules, &rules)
	pl.load(Q.Policies, &policies)
	pl.load(Q.Statistics, &stats)
	pl.load(Q.Comments, &comments)
	pl.load(Q.Grants, &grants)
	pl.load(Q.Unsupported, &unsup)
	pl.load(Q.IgnoredDeps, &deps)
	pl.load(Q.SchemaInfo, &schemaInfo)
	if pl.err != nil {
		return nil, pl.err
	}

	// Objects that depend on ignored tables are skipped (with a warning).
	depOn := map[string]bool{} // "pg_class:oid", "pg_proc:oid", "pg_type:oid"
	for _, d := range deps {
		depOn[fmt.Sprintf("%s:%d", d.Catalog, d.OID)] = true
	}
	skipReason := func(catalog string, oid int64) string {
		if depOn[fmt.Sprintf("%s:%d", catalog, oid)] {
			return "depends on an ignored table"
		}
		return ""
	}
	for _, u := range unsup {
		p.Warnings = append(p.Warnings, fmt.Sprintf("%d %s(s) in the source schema are not copied (not supported)", u.N, u.Kind))
	}

	// ---- types
	for _, e := range enums {
		labels := make([]string, len(e.Labels))
		for i, l := range e.Labels {
			labels[i] = quoteLiteral(l)
		}
		pl.add(&p.Pre, "type", e.Name, fmt.Sprintf("CREATE TYPE %s AS ENUM (%s)", pl.T(e.Name), strings.Join(labels, ", ")))
	}
	for _, d := range domains {
		var b strings.Builder
		fmt.Fprintf(&b, "CREATE DOMAIN %s AS %s", pl.T(d.Name), d.Base)
		if d.Collation != nil {
			b.WriteString(" COLLATE " + *d.Collation)
		}
		if d.Def != nil {
			b.WriteString(" DEFAULT " + *d.Def)
		}
		if d.NotNull {
			b.WriteString(" NOT NULL")
		}
		for _, c := range d.Checks {
			fmt.Fprintf(&b, " CONSTRAINT %s %s", quoteIdent(c.Name), c.Def)
		}
		st := pl.add(&p.Pre, "type", d.Name, b.String())
		st.Skip = skipReason("pg_type", d.OID)
	}
	for _, c := range composites {
		attrs := make([]string, len(c.Attrs))
		for i, a := range c.Attrs {
			attrs[i] = quoteIdent(a.Name) + " " + a.Type
			if a.Collation != nil {
				attrs[i] += " COLLATE " + *a.Collation
			}
		}
		st := pl.add(&p.Pre, "type", c.Name, fmt.Sprintf("CREATE TYPE %s AS (%s)", pl.T(c.Name), strings.Join(attrs, ", ")))
		st.Skip = skipReason("pg_type", c.OID)
	}
	for _, r := range ranges {
		opts := []string{"SUBTYPE = " + r.Subtype}
		if r.Opclass != nil {
			opts = append(opts, "SUBTYPE_OPCLASS = "+*r.Opclass)
		}
		if r.Collation != nil {
			opts = append(opts, "COLLATION = "+*r.Collation)
		}
		if r.Subdiff != nil {
			opts = append(opts, "SUBTYPE_DIFF = "+*r.Subdiff)
		}
		if r.Multirange != "" {
			opts = append(opts, "MULTIRANGE_TYPE_NAME = "+pl.T(r.Multirange))
		}
		if r.Canonical != nil {
			p.Warnings = append(p.Warnings, fmt.Sprintf("range type %s: CANONICAL function %s is not copied", r.Name, *r.Canonical))
		}
		pl.add(&p.Pre, "type", r.Name, fmt.Sprintf("CREATE TYPE %s AS RANGE (%s)", pl.T(r.Name), strings.Join(opts, ", ")))
	}

	// ---- functions (SQL-standard bodies need the tables: they go after them)
	var lateFunctions []Step
	for _, f := range functions {
		if f.Kind == "a" || f.Def == nil {
			continue // aggregates: reported as unsupported
		}
		def, changed := rewriteSchema(*f.Def, pl.src, pl.tgt)
		if changed {
			p.Warnings = append(p.Warnings, fmt.Sprintf("function %s(%s): the source schema name was replaced in its definition; check the body", f.Name, f.Args))
		}
		st := Step{Kind: "function", Name: f.Name + "(" + f.Args + ")", SQL: strings.TrimSpace(def), Skip: skipReason("pg_proc", f.OID)}
		p.Counts["function"]++
		if f.SQLBody {
			lateFunctions = append(lateFunctions, st)
		} else {
			p.Pre = append(p.Pre, st)
		}
	}

	// ---- sequences
	createdSeq := map[string]bool{}
	for _, s := range sequences {
		unlogged := ""
		if s.Unlogged {
			unlogged = "UNLOGGED "
		}
		pl.add(&p.Pre, "sequence", s.Name, fmt.Sprintf("CREATE %sSEQUENCE %s AS %s INCREMENT BY %d MINVALUE %d MAXVALUE %d START WITH %d CACHE %d %s",
			unlogged, pl.T(s.Name), s.Type, s.Inc, s.Min, s.Max, s.Start, s.Cache, cycle(s.Cycle)))
		createdSeq[s.Name] = true
	}

	// ---- tables
	colsOf := map[string][]rColumn{}
	for _, c := range columns {
		colsOf[c.TableName] = append(colsOf[c.TableName], c)
	}
	nnName := map[string]string{} // "table.column" -> constraint name (PG 18)
	for _, n := range notNulls {
		nnName[n.TableName+"."+n.Column] = n.Name
	}
	tableKind := map[string]string{}
	created := map[string]bool{} // tables, partitions, views that will exist
	// partitions of ignored tables are ignored too (parents come first in the list)
	for _, t := range tables {
		if t.PartitionOf != nil && pl.ignored[*t.PartitionOf] {
			pl.ignored[t.Name] = true
		}
	}
	var postTable, rls []Step
	for _, t := range tables {
		if pl.ignored[t.Name] {
			continue
		}
		created[t.Name] = true
		tableKind[t.Name] = t.Kind
		var b strings.Builder
		b.WriteString("CREATE ")
		if t.Persistence == "u" {
			b.WriteString("UNLOGGED ")
		}
		b.WriteString("TABLE " + pl.T(t.Name))
		if t.IsPartition && t.PartitionOf != nil && t.Bound != nil {
			fmt.Fprintf(&b, " PARTITION OF %s %s", pl.T(*t.PartitionOf), *t.Bound)
		} else {
			var defs []string
			for _, c := range colsOf[t.Name] {
				if !c.IsLocal {
					continue // inherited from a parent table
				}
				defs = append(defs, pl.columnDef(c, nnName[t.Name+"."+c.Name]))
				if c.IdentitySeq != nil {
					createdSeq[c.IdentitySeq.Name] = true
				}
			}
			b.WriteString(" (\n    " + strings.Join(defs, ",\n    ") + "\n)")
			if len(t.Inherits) > 0 {
				parents := make([]string, len(t.Inherits))
				for i, x := range t.Inherits {
					parents[i] = pl.T(x)
				}
				b.WriteString(" INHERITS (" + strings.Join(parents, ", ") + ")")
			}
		}
		if t.PartKey != nil {
			b.WriteString(" PARTITION BY " + *t.PartKey)
		}
		if len(t.Options) > 0 {
			b.WriteString(" WITH (" + strings.Join(t.Options, ", ") + ")")
		}
		kind := "table"
		if t.IsPartition {
			kind = "partition"
		}
		pl.add(&p.Pre, kind, t.Name, b.String())
		if !t.IsPartition {
			p.Tables = append(p.Tables, TableRef{pl.tgt, t.Name})
		}
		// Row level security is switched on after the data: COPY into a table with
		// forced RLS is refused.
		if t.RLS {
			rls = append(rls, Step{Kind: "row level security", Name: t.Name, SQL: "ALTER TABLE " + pl.T(t.Name) + " ENABLE ROW LEVEL SECURITY"})
		}
		if t.ForceRLS {
			rls = append(rls, Step{Kind: "row level security", Name: t.Name, SQL: "ALTER TABLE " + pl.T(t.Name) + " FORCE ROW LEVEL SECURITY"})
		}
	}
	for _, s := range sequences {
		if s.OwnedBy != nil && created[s.OwnedBy.Table] {
			postTable = append(postTable, Step{Kind: "sequence owner", Name: s.Name,
				SQL: fmt.Sprintf("ALTER SEQUENCE %s OWNED BY %s.%s", pl.T(s.Name), pl.T(s.OwnedBy.Table), quoteIdent(s.OwnedBy.Column))})
		}
	}
	p.Pre = append(p.Pre, postTable...)
	p.Pre = append(p.Pre, lateFunctions...)

	// ---- constraints: keys, checks, exclusions first, foreign keys after them
	var fks []Step
	for _, c := range cons {
		if !created[c.TableName] {
			continue
		}
		sql := fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s %s", pl.T(c.TableName), quoteIdent(c.Name), c.Def)
		if c.Type == "f" {
			if c.RefSchema != nil && *c.RefSchema == pl.src && c.RefTable != nil && !created[*c.RefTable] {
				continue // points to an ignored table: not created
			}
			if c.RefSchema != nil && c.RefTable != nil && pl.othersIgn[*c.RefSchema][*c.RefTable] {
				continue // points to an ignored table in another selected schema
			}
			if pl.toStructureOnly(c.TableName, c.RefSchema, c.RefTable) {
				// The rows of the child are copied, its parents are not: the existing
				// rows are not checked, new rows are (a failure is only a warning, e.g.
				// NOT VALID on a partitioned table before PostgreSQL 18).
				fks = append(fks, Step{Kind: "foreign key", Name: c.Name, SQL: notValidFK(sql, c.Def),
					Skip: notValidSkip})
				p.Counts["foreign key (NOT VALID)"]++
				continue
			}
			fks = append(fks, Step{Kind: "foreign key", Name: c.Name, SQL: sql})
			p.Counts["foreign key"]++
			continue
		}
		kind := map[string]string{"p": "primary key", "u": "unique", "c": "check", "x": "exclusion"}[c.Type]
		pl.add(&p.Post, kind, c.Name, sql)
	}
	for _, ix := range indexes {
		if ix.TableKind == "m" {
			continue // created after the materialized view
		}
		if created[ix.TableName] {
			def := pl.retarget(ix.Def)
			if ix.TableKind == "p" {
				// PostgreSQL writes ON ONLY for a partitioned table; without ONLY the
				// partitions get their index automatically.
				def = strings.Replace(def, " ON ONLY ", " ON ", 1)
			}
			pl.add(&p.Post, "index", ix.Name, def)
		}
	}
	p.Post = append(p.Post, fks...)
	p.Post = append(p.Post, rls...)

	// ---- views in dependency order
	viewByName := map[string]rView{}
	for _, v := range views {
		viewByName[v.Name] = v
	}
	for _, v := range orderViews(views, viewDeps, pl.src) {
		reason := skipReason("pg_class", v.OID)
		if reason == "" {
			created[v.Name] = true
		}
		with := ""
		if len(v.Options) > 0 {
			with = " WITH (" + strings.Join(v.Options, ", ") + ")"
		}
		def := strings.TrimSuffix(strings.TrimSpace(v.Def), ";")
		var st *Step
		if v.Kind == "m" {
			st = pl.add(&p.Post, "materialized view", v.Name, fmt.Sprintf("CREATE MATERIALIZED VIEW %s%s AS\n%s\nWITH NO DATA", pl.T(v.Name), with, def))
		} else {
			st = pl.add(&p.Post, "view", v.Name, fmt.Sprintf("CREATE VIEW %s%s AS\n%s", pl.T(v.Name), with, def))
		}
		st.Skip = reason
		if reason != "" {
			continue
		}
		if v.Kind == "m" {
			for _, ix := range indexes {
				if ix.TableName == v.Name {
					pl.add(&p.Post, "index", ix.Name, pl.retarget(ix.Def))
				}
			}
		}
	}

	// ---- triggers, rules, policies, statistics
	for _, t := range triggers {
		if !created[t.TableName] {
			continue
		}
		pl.add(&p.Post, "trigger", t.Name, pl.retarget(t.Def))
		alter := map[string]string{"D": "DISABLE TRIGGER", "R": "ENABLE REPLICA TRIGGER", "A": "ENABLE ALWAYS TRIGGER"}[t.Enabled]
		if alter != "" {
			p.Post = append(p.Post, Step{Kind: "trigger state", Name: t.Name,
				SQL: fmt.Sprintf("ALTER TABLE %s %s %s", pl.T(t.TableName), alter, quoteIdent(t.Name))})
		}
	}
	for _, r := range rules {
		if created[r.TableName] {
			pl.add(&p.Post, "rule", r.Name, pl.retarget(strings.TrimSuffix(strings.TrimSpace(r.Def), ";")))
		}
	}
	for _, po := range policies {
		if !created[po.TableName] {
			continue
		}
		var b strings.Builder
		fmt.Fprintf(&b, "CREATE POLICY %s ON %s AS ", quoteIdent(po.Name), pl.T(po.TableName))
		if po.Permissive {
			b.WriteString("PERMISSIVE")
		} else {
			b.WriteString("RESTRICTIVE")
		}
		cmd := map[string]string{"r": "SELECT", "a": "INSERT", "w": "UPDATE", "d": "DELETE"}[po.Cmd]
		if cmd == "" {
			cmd = "ALL"
		}
		b.WriteString(" FOR " + cmd)
		if len(po.Roles) > 0 {
			b.WriteString(" TO " + strings.Join(po.Roles, ", "))
		}
		if po.Qual != nil {
			b.WriteString(" USING (" + *po.Qual + ")")
		}
		if po.WithCheck != nil {
			b.WriteString(" WITH CHECK (" + *po.WithCheck + ")")
		}
		st := pl.add(&p.Post, "policy", po.Name, b.String())
		st.Tolerate = []string{"42704"} // a role that does not exist on the target
	}
	for _, s := range stats {
		if created[s.TableName] {
			pl.add(&p.Post, "statistics", s.Name, pl.retarget(s.Def))
		}
	}

	// ---- finishing: comments, grants, sequence values, refresh, owners
	if len(schemaInfo) > 0 && schemaInfo[0].Comment != nil {
		pl.add(&p.Final, "comment", pl.tgt, fmt.Sprintf("COMMENT ON SCHEMA %s IS %s", quoteIdent(pl.tgt), quoteLiteral(*schemaInfo[0].Comment)))
	}
	missing := []string{"42P01", "42704", "42883"} // object or role does not exist (skipped objects)
	for _, c := range comments {
		if c.Kind == "AGGREGATE" {
			continue
		}
		ref, onRel := pl.commentTarget(c)
		if onRel != "" && pl.ignored[onRel] {
			continue
		}
		st := pl.add(&p.Final, "comment", ref, fmt.Sprintf("COMMENT ON %s IS %s", ref, quoteLiteral(c.Comment)))
		st.Tolerate = missing
	}
	pl.addGrants(grants, created, missing)
	for _, s := range seqValues {
		if createdSeq[s.Name] {
			pl.add(&p.Final, "sequence value", s.Name, fmt.Sprintf("SELECT setval(%s, %d, true)", quoteLiteral(pl.T(s.Name)), s.LastValue))
		}
	}
	for _, v := range views {
		if v.Kind == "m" && created[v.Name] {
			st := pl.add(&p.Final, "refresh", v.Name, "REFRESH MATERIALIZED VIEW "+pl.T(v.Name))
			st.Tolerate = missing
		}
	}
	pl.addOwners(owner, enums, domains, composites, ranges, functions, sequences, tables, views, stats, created)

	// References to the other selected schemas (they are written with their
	// schema name) point to their target schemas.
	if len(pl.others) > 0 {
		names := make([]string, 0, len(pl.others))
		for s := range pl.others {
			names = append(names, s)
		}
		sort.Strings(names)
		for _, list := range []*[]Step{&p.Pre, &p.Post, &p.Final, &p.Owners} {
			for i := range *list {
				st := &(*list)[i]
				for _, s := range names {
					t := pl.others[s]
					st.SQL, _ = rewriteSchemaSQL(st.SQL, s, t, rewriteOpts{regnamespace: true})
				}
			}
		}
	}

	// 'src'::regnamespace is a reference to the schema itself (not resolved through
	// the search_path): point it to the target.
	for _, list := range []*[]Step{&p.Pre, &p.Post, &p.Final, &p.Owners} {
		for i := range *list {
			st := &(*list)[i]
			if out, n := rewriteSchemaSQL(st.SQL, pl.src, pl.tgt, rewriteOpts{regnamespace: true, noIdents: true}); n > 0 {
				st.SQL = out
				w := fmt.Sprintf("%s %s: the schema reference '%s'::regnamespace now points to the target schema", st.Kind, st.Name, pl.src)
				p.Warnings = append(p.Warnings, w)
				p.Rewrites = append(p.Rewrites, w)
			}
		}
	}
	pl.reviewDefinitions()
	return p, nil
}

// reviewDefinitions (1.5.0, BUG-003): after rewriting, every copied definition
// is checked for a source schema it still mentions (a literal, a name in
// another context), and for dynamic SQL, whose schema names cannot be
// rewritten. Each finding is a warning (Log, Structure SQL, audit report): in
// the source database such code can still read or write the source schema.
func (pl *planner) reviewDefinitions() {
	p := pl.p
	srcs := []string{pl.src}
	for s := range pl.others {
		srcs = append(srcs, s)
	}
	sort.Strings(srcs[1:])
	reviewed := map[string]bool{"function": true, "view": true, "materialized view": true, "trigger": true, "rule": true, "policy": true}
	for _, list := range [][]Step{p.Pre, p.Post} {
		for _, st := range list {
			if !reviewed[st.Kind] {
				continue
			}
			what := fmt.Sprintf("%s %s.%s", st.Kind, pl.tgt, st.Name)
			p.Review = append(p.Review, sourceMentions(what, st.SQL, srcs)...)
			if st.Kind == "function" && hasDynamicSQL(st.SQL) {
				p.Review = append(p.Review, what+": contains dynamic SQL (EXECUTE, format, quote_ident or dblink): review separately")
			}
		}
	}
	p.Warnings = append(p.Warnings, p.Review...)
}

func cycle(c bool) string {
	if c {
		return "CYCLE"
	}
	return "NO CYCLE"
}

func (pl *planner) columnDef(c rColumn, nnName string) string {
	s := quoteIdent(c.Name) + " " + c.Type
	if c.Collation != nil {
		s += " COLLATE " + *c.Collation
	}
	switch {
	case c.Generated == "s" && c.Def != nil:
		s += " GENERATED ALWAYS AS (" + *c.Def + ") STORED"
	case c.Generated == "v" && c.Def != nil:
		s += " GENERATED ALWAYS AS (" + *c.Def + ") VIRTUAL"
	case c.Identity != "" && c.IdentitySeq != nil:
		mode := "BY DEFAULT"
		if c.Identity == "a" {
			mode = "ALWAYS"
		}
		q := c.IdentitySeq
		s += fmt.Sprintf(" GENERATED %s AS IDENTITY (SEQUENCE NAME %s START WITH %d INCREMENT BY %d MINVALUE %d MAXVALUE %d CACHE %d %s)",
			mode, pl.T(q.Name), q.Start, q.Inc, q.Min, q.Max, q.Cache, cycle(q.Cycle))
	case c.Def != nil:
		s += " DEFAULT " + *c.Def
	}
	if c.NotNull {
		if nnName != "" {
			s += " CONSTRAINT " + quoteIdent(nnName) + " NOT NULL"
		} else {
			s += " NOT NULL"
		}
	}
	return s
}

// commentTarget returns the object reference for COMMENT ON and the relation it belongs to.
func (pl *planner) commentTarget(c rComment) (ref, rel string) {
	sub := ""
	if c.Sub != nil {
		sub = *c.Sub
	}
	switch c.Kind {
	case "COLUMN":
		return "COLUMN " + pl.T(c.Rel) + "." + quoteIdent(sub), c.Rel
	case "CONSTRAINT", "TRIGGER", "RULE", "POLICY":
		return c.Kind + " " + quoteIdent(sub) + " ON " + pl.T(c.Rel), c.Rel
	case "DOMAIN CONSTRAINT":
		return "CONSTRAINT " + quoteIdent(sub) + " ON DOMAIN " + pl.T(c.Rel), ""
	case "FUNCTION", "PROCEDURE":
		args := ""
		if c.Args != nil {
			args = *c.Args
		}
		return c.Kind + " " + pl.T(c.Rel) + "(" + args + ")", ""
	case "TABLE", "VIEW", "MATERIALIZED VIEW", "FOREIGN TABLE":
		return c.Kind + " " + pl.T(c.Rel), c.Rel
	default: // SEQUENCE, INDEX, TYPE, DOMAIN, STATISTICS
		return c.Kind + " " + pl.T(c.Rel), ""
	}
}

func (pl *planner) addGrants(grants []rGrant, created map[string]bool, missing []string) {
	p := pl.p
	revoked := map[string]bool{}
	for _, g := range grants {
		args := ""
		if g.Args != nil {
			args = *g.Args
		}
		var obj string
		switch g.Kind {
		case "TABLE", "SEQUENCE", "COLUMN":
			if pl.ignored[g.Obj] || (g.Kind != "SEQUENCE" && !created[g.Obj]) {
				continue
			}
			obj = "TABLE " + pl.T(g.Obj)
			if g.Kind == "SEQUENCE" {
				obj = "SEQUENCE " + pl.T(g.Obj)
			}
		case "ROUTINE":
			obj = "ROUTINE " + pl.T(g.Obj) + "(" + args + ")"
		case "TYPE":
			obj = "TYPE " + pl.T(g.Obj)
		case "SCHEMA":
			obj = "SCHEMA " + quoteIdent(pl.tgt)
		}
		// A routine or type with its own privileges loses the default PUBLIC rights first.
		if (g.Kind == "ROUTINE" || g.Kind == "TYPE") && !revoked[obj] {
			revoked[obj] = true
			st := pl.add(&p.Final, "grant", obj, "REVOKE ALL ON "+obj+" FROM PUBLIC")
			st.Tolerate = missing
		}
		if g.IsOwner {
			continue // the owner has all rights anyway
		}
		if !g.Known {
			p.Warnings = append(p.Warnings, fmt.Sprintf("%s on %s was granted to a role that no longer exists: skipped", g.Priv, obj))
			continue
		}
		priv := g.Priv
		if g.Kind == "COLUMN" && g.Sub != nil {
			priv += " (" + quoteIdent(*g.Sub) + ")"
		}
		sql := fmt.Sprintf("GRANT %s ON %s TO %s", priv, obj, g.Grantee)
		if g.Grantable {
			sql += " WITH GRANT OPTION"
		}
		st := pl.add(&p.Final, "grant", obj, sql)
		st.Tolerate = missing // role missing on the target server: warning
	}
}

func (pl *planner) addOwners(owner string, enums []rEnum, domains []rDomain, composites []rComposite, ranges []rRange,
	functions []rFunction, sequences []rSequence, tables []rTable, views []rView, stats []rStatistic, created map[string]bool) {
	if owner == "" {
		return
	}
	p := pl.p
	o := " OWNER TO " + quoteIdent(owner)
	add := func(name, sql string) {
		st := pl.add(&p.Owners, "owner", name, sql)
		st.Tolerate = []string{"42P01", "42883"} // objects that were skipped
	}
	add(pl.tgt, "ALTER SCHEMA "+quoteIdent(pl.tgt)+o)
	for _, e := range enums {
		add(e.Name, "ALTER TYPE "+pl.T(e.Name)+o)
	}
	for _, d := range domains {
		add(d.Name, "ALTER DOMAIN "+pl.T(d.Name)+o)
	}
	for _, c := range composites {
		add(c.Name, "ALTER TYPE "+pl.T(c.Name)+o)
	}
	for _, r := range ranges {
		add(r.Name, "ALTER TYPE "+pl.T(r.Name)+o)
	}
	for _, f := range functions {
		if f.Kind != "a" {
			add(f.Name, "ALTER ROUTINE "+pl.T(f.Name)+"("+f.Args+")"+o)
		}
	}
	for _, s := range sequences {
		if s.OwnedBy == nil || !created[s.OwnedBy.Table] { // owned sequences follow their table
			add(s.Name, "ALTER SEQUENCE "+pl.T(s.Name)+o)
		}
	}
	for _, t := range tables {
		if created[t.Name] {
			add(t.Name, "ALTER TABLE "+pl.T(t.Name)+o)
		}
	}
	for _, v := range views {
		if created[v.Name] {
			kind := "VIEW "
			if v.Kind == "m" {
				kind = "MATERIALIZED VIEW "
			}
			add(v.Name, "ALTER "+kind+pl.T(v.Name)+o)
		}
	}
	for _, s := range stats {
		if created[s.TableName] {
			add(s.Name, "ALTER STATISTICS "+pl.T(s.Name)+o)
		}
	}
}

// orderViews sorts views so that a view comes after the views it uses.
func orderViews(views []rView, deps []rViewDep, src string) []rView {
	byName := map[string]rView{}
	for _, v := range views {
		byName[v.Name] = v
	}
	uses := map[string][]string{}
	for _, d := range deps {
		u := strings.TrimPrefix(strings.TrimPrefix(d.Uses, quoteIdent(src)+"."), src+".")
		u = strings.Trim(u, `"`)
		if _, ok := byName[u]; ok && u != d.View {
			uses[d.View] = append(uses[d.View], u)
		}
	}
	var out []rView
	done, busy := map[string]bool{}, map[string]bool{}
	var visit func(string)
	visit = func(n string) {
		if done[n] || busy[n] {
			return
		}
		busy[n] = true
		deps := uses[n]
		sort.Strings(deps)
		for _, d := range deps {
			visit(d)
		}
		done[n] = true
		out = append(out, byName[n])
	}
	for _, v := range views {
		visit(v.Name)
	}
	return out
}

// retarget points schema-qualified names in a generated definition (index,
// trigger, rule, statistics: PostgreSQL always qualifies the table there) to the target.
func (pl *planner) retarget(def string) string {
	out, _ := replaceSchemaRefs(def, pl.src, pl.tgt)
	return out
}

// replaceSchemaRefs replaces schema references src.name by the target schema
// (1.5.0, BUG-003: with the SQL lexer, so literals, comments and names that only
// look like the schema stay as they are).
func replaceSchemaRefs(def, src, tgt string) (string, int) {
	return rewriteSchemaSQL(def, src, tgt, rewriteOpts{})
}

// rewriteSchema replaces references to the source schema in a function
// definition: header, body and SET search_path. It reports whether anything
// besides the function's own name was replaced.
func rewriteSchema(def, src, tgt string) (string, bool) {
	out, n := rewriteSchemaSQL(def, src, tgt, rewriteOpts{searchPath: true})
	return out, n > 1 // the header always contains one reference
}

var simpleIdent = regexp.MustCompile(`^[a-z_][a-z0-9_$]*$`)

// Script returns the whole plan as one SQL text (for viewing or running by hand).
func (p *StructurePlan) Script(dataNote string) string {
	var b strings.Builder
	if len(p.Pairs) > 1 {
		fmt.Fprintf(&b, "-- pgTestBuilder: structure of schemas %s rebuilt as %s\n", p.Src, p.Tgt)
	} else {
		fmt.Fprintf(&b, "-- pgTestBuilder: structure of schema %s rebuilt as %s\n", p.Src, p.Tgt)
	}
	b.WriteString("-- pgTestBuilder runs every statement in a savepoint and retries statements that fail\n")
	b.WriteString("-- because something they need does not exist yet; run by hand, the order below may need a tweak.\n\n")
	b.WriteString("BEGIN;\nSET LOCAL check_function_bodies = off;\n")
	fmt.Fprintf(&b, "SET LOCAL search_path = %s;\n", p.searchPath())
	if len(p.External) > 0 {
		fmt.Fprintf(&b, "-- WARNING: DROP SCHEMA ... CASCADE below also drops %d object(s) in other schemas\n"+
			"-- (found at the target check):\n", len(p.External))
		for _, e := range p.External {
			fmt.Fprintf(&b, "--   %s\n", e)
		}
	}
	for _, t := range p.TargetSchemas() {
		fmt.Fprintf(&b, "DROP SCHEMA IF EXISTS %s CASCADE;\nCREATE SCHEMA %s;\n", quoteIdent(t), quoteIdent(t))
	}
	section := func(title string, steps []Step) {
		fmt.Fprintf(&b, "\n-- ================================================== %s\n", title)
		for _, s := range steps {
			if s.Skip != "" {
				fmt.Fprintf(&b, "\n-- skipped if it fails: %s\n", s.Skip)
			}
			b.WriteString("\n" + s.SQL + ";\n")
		}
	}
	section("before the data", p.Pre)
	fmt.Fprintf(&b, "\n-- ================================================== data\n-- %s\n", dataNote)
	section("after the data", p.Post)
	section("finishing", p.Final)
	if len(p.Tables) > 0 {
		fmt.Fprintf(&b, "\n-- ANALYZE of the %d tables (only when data was copied)\n", len(p.Tables))
	}
	section("owners", p.Owners)
	b.WriteString("\nCOMMIT;\n")
	return b.String()
}

// searchPath lists the target schemas, quoted, for search_path.
func (p *StructurePlan) searchPath() string {
	q := make([]string, len(p.Pairs))
	for i, sp := range p.Pairs {
		q[i] = quoteIdent(sp.Tgt)
	}
	return strings.Join(q, ", ")
}

// Summary lists the number of objects per kind.
func (p *StructurePlan) Summary() string {
	kinds := make([]string, 0, len(p.Counts))
	for k := range p.Counts {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	parts := make([]string, len(kinds))
	for i, k := range kinds {
		parts[i] = fmt.Sprintf("%d %s", p.Counts[k], k)
	}
	return strings.Join(parts, ", ")
}
