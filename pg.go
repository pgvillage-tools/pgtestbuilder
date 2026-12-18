package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
)

// PostgreSQL 15 or newer (regexp_substr in the masking functions needs 15); the
// target runs the same or a newer major version than the source.
const minServerVersion = 150000

func connect(ctx context.Context, c ConnSettings) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig(c.URL())
	if err != nil {
		return nil, err
	}
	// every statement of the connection goes to the detailed log when it is on
	cfg.Tracer = pgTracer{conn: c.String()}
	t0 := time.Now()
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		dlog("connect", c.String(), time.Since(t0), -1, "failed: "+err.Error())
		return nil, err
	}
	dlog("connect", c.String(), time.Since(t0), -1, "connected (sslmode "+c.SSLMode+")")
	if w := sslWarning(c); w != "" {
		dlogf("connect", c.String(), "⚠ %s", w)
	}
	return conn, nil
}

// productName is the server product as version() reports it, without the
// platform part: "PostgreSQL 18.6", "PostgreSQL 16.4 (Debian 16.4-1.pgdg120+1)",
// or the text of a fork.
func productName(v, version string) string {
	v = strings.TrimSpace(v)
	if i := strings.Index(v, " on "); i > 0 {
		v = v[:i]
	}
	if v == "" {
		return "PostgreSQL " + version
	}
	if len(v) > 120 {
		v = v[:120] + "…"
	}
	return v
}

// forkMarkers name commercial products built on PostgreSQL whose version()
// still starts with "PostgreSQL".
var forkMarkers = []string{"enterprisedb", "advanced server", "postgres plus", "greenplum", "postgres pro", "postgrespro"}

// notRegularPostgreSQL says whether the product is not regular PostgreSQL:
// version() does not start with "PostgreSQL", or it names a known fork.
// Distribution builds (Debian, Ubuntu, Red Hat, ...) count as regular.
func notRegularPostgreSQL(product string) bool {
	if !strings.HasPrefix(product, "PostgreSQL ") {
		return true
	}
	l := strings.ToLower(product)
	for _, m := range forkMarkers {
		if strings.Contains(l, m) {
			return true
		}
	}
	return false
}

func checkVersion(cs *Checks, what string, s ServerInfo) {
	if s.VersionNum < minServerVersion {
		cs.add(CheckError, "%s runs %s; pgTestBuilder needs PostgreSQL 15 or newer", what, s.Product)
	} else {
		cs.add(CheckOK, "%s runs %s", what, s.Product)
	}
	if notRegularPostgreSQL(s.Product) {
		cs.add(CheckWarn, "%s is not regular PostgreSQL: pgTestBuilder is tested with PostgreSQL; tables, keys, "+
			"indexes, views and data are copied, objects specific to this product (e.g. packages, synonyms) are not", what)
	}
}

// checkSource verifies the source login and schema.
func checkSource(ctx context.Context, conn *pgx.Conn, c ConnSettings) (ServerInfo, Checks, error) {
	var cs Checks
	info, err := serverInfo(ctx, conn)
	if err != nil {
		return info, cs, err
	}
	checkVersion(&cs, "Source", info)
	identityChecks(&cs, "Source", info)
	info.Security = connSecurity(ctx, conn, c)
	securityChecks(&cs, "Source connection:", info.Security)
	superuserCheck(&cs, "Source", c.User, info)

	var temp bool
	if err := conn.QueryRow(ctx, "SELECT has_database_privilege(current_database(), 'TEMP')").Scan(&temp); err != nil {
		return info, cs, err
	}
	for _, schema := range c.SchemaList() {
		var exists bool
		if err := conn.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = $1)", schema).Scan(&exists); err != nil {
			return info, cs, err
		}
		if !exists {
			// only schemas with tables (EDB also keeps packages and types in pg_namespace)
			var list string
			var empty int
			_ = conn.QueryRow(ctx, `
SELECT coalesce(string_agg(nspname, ', ' ORDER BY nspname) FILTER (WHERE tables > 0), '(none)'),
       count(*) FILTER (WHERE tables = 0)::int
FROM (SELECT n.nspname::text AS nspname,
             count(c.oid) FILTER (WHERE c.relkind IN ('r', 'p') AND NOT c.relispartition) AS tables
      FROM pg_namespace n LEFT JOIN pg_class c ON c.relnamespace = n.oid
      WHERE n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema'
      GROUP BY n.nspname) s`).Scan(&list, &empty)
			extra := ""
			if empty > 0 {
				extra = fmt.Sprintf(" (and %d without tables)", empty)
			}
			cs.add(CheckError, "Schema %q does not exist in %s. Schemas with tables there: %s%s", schema, info.Database, list, extra)
			continue
		}
		var usage bool
		var noSelect int
		if err := conn.QueryRow(ctx, `
SELECT has_schema_privilege($1, 'USAGE'),
       (SELECT count(*)::int FROM pg_class t JOIN pg_namespace n ON n.oid = t.relnamespace
         WHERE n.nspname = $1 AND t.relkind IN ('r', 'p') AND NOT has_table_privilege(t.oid, 'SELECT'))`,
			schema).Scan(&usage, &noSelect); err != nil {
			return info, cs, err
		}
		if !usage {
			cs.add(CheckError, "Login %q has no USAGE right on schema %q", c.User, schema)
		}
		if noSelect > 0 {
			cs.add(CheckWarn, "Login %q cannot read %d table(s) in schema %q", c.User, noSelect, schema)
		}
	}
	if temp {
		cs.add(CheckOK, "Login may create temporary tables (needed to select rows)")
	} else {
		cs.add(CheckWarn, "Login %q may not create temporary tables: selecting rows will fail (GRANT TEMP ON DATABASE)", c.User)
	}
	return info, cs, nil
}

// identityChecks reports which cluster and database a connection reaches.
func identityChecks(cs *Checks, what string, info ServerInfo) {
	if info.Known() {
		cs.add(CheckOK, "%s is %s", what, info.IdentityText())
	} else {
		cs.add(CheckWarn, "%s is %s: the login may not run pg_control_system(), so the cluster cannot be identified; "+
			"source and target count as possibly the same database", what, info.IdentityText())
	}
}

// roleSetSQL: may the current login make a role the owner of objects? PostgreSQL
// 16 and newer know the SET option of a role membership; 15 has membership only.
func roleSetSQL(versionNum int) string {
	priv := "SET"
	if versionNum < 160000 {
		priv = "MEMBER"
	}
	return `
SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1),
       CASE WHEN EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)
            THEN pg_has_role(current_user, $1, '` + priv + `') ELSE false END`
}

// checkTarget verifies the target login and schema against the agreed rules.
// reg is targets.json (nil: none).
func checkTarget(ctx context.Context, conn *pgx.Conn, tgt, src ConnSettings, srcInfo ServerInfo, reg *TargetRegistry) (ServerInfo, TargetState, Checks, error) {
	var cs Checks
	var st TargetState
	info, err := serverInfo(ctx, conn)
	if err != nil {
		return info, st, cs, err
	}
	checkVersion(&cs, "Target", info)
	identityChecks(&cs, "Target", info)
	info.Security = connSecurity(ctx, conn, tgt)
	securityChecks(&cs, "Target connection:", info.Security)
	superuserCheck(&cs, "Target", tgt.User, info)
	if info.Production() {
		cs.add(CheckError, "The target database %s is labelled %s (%s): pgTestBuilder does not build into it",
			info.Database, info.Environment, envSetting)
	}
	if srcInfo.VersionNum > 0 && info.VersionNum/10000 < srcInfo.VersionNum/10000 {
		// the structure is copied as the source describes it: an older server may
		// not know its syntax (e.g. NOT ENFORCED or virtual generated columns)
		cs.add(CheckError, "Target runs PostgreSQL %s, the source %s: the target must run the same or a newer "+
			"major version than the source", info.Version, srcInfo.Version)
	}

	tgts, srcs := tgt.SchemaList(), src.SchemaList()
	switch {
	case len(tgts) == 0:
		cs.add(CheckError, "Enter a target schema name")
		return info, st, cs, nil
	case len(tgts) != len(srcs):
		cs.add(CheckError, "Enter %d target schemas, one for each source schema (%s), separated by commas; got %d",
			len(srcs), joinSchemas(srcs), len(tgts))
		return info, st, cs, nil
	}
	seen := map[string]bool{}
	for _, t := range tgts {
		switch {
		case len(t) > maxIdentLen:
			cs.add(CheckError, "Target schema name %q is %d characters; PostgreSQL allows at most %d", t, len(t), maxIdentLen)
		case strings.HasPrefix(t, "pg_") || t == "information_schema" || t == "public":
			cs.add(CheckError, "Schema %q cannot be used as target: it would be dropped and rebuilt", t)
		case seen[t]:
			cs.add(CheckError, "Target schema %q is used twice", t)
		}
		seen[t] = true
	}
	if cs.HasError() {
		return info, st, cs, nil
	}

	if bad := reg.Refused(tgt); len(bad) > 0 {
		cs.add(CheckError, "Not a registered test target (%s): %s", reg.Path, strings.Join(bad, ", "))
		return info, st, cs, nil
	}
	if same, known := sameDatabase(info, srcInfo); same || !known {
		st.SameDatabase, st.MaybeSame = same, !known
		for _, t := range tgts {
			if contains(srcs, t) {
				st.NameClash = true
				if known {
					cs.add(CheckError, "Target %s is a source schema in %s: that would destroy the source", t, info.Database)
				} else {
					cs.add(CheckError, "Target %s has the name of a source schema, and source and target cannot be told apart "+
						"(cluster not identifiable): that could destroy the source", t)
				}
				return info, st, cs, nil
			}
		}
		switch {
		case !known:
			cs.add(CheckWarn, "Source and target cannot be told apart (cluster not identifiable): target schema names must differ from the source schemas")
		case len(tgts) == 1:
			cs.add(CheckOK, "Target is in the same database as the source, in a different schema")
		default:
			cs.add(CheckOK, "Target is in the same database as the source, in different schemas")
		}
	}
	if len(tgts) > 1 {
		for i, t := range tgts {
			cs.add(CheckOK, "%s → %s", srcs[i], t)
		}
	}

	var create bool
	if err := conn.QueryRow(ctx, "SELECT has_database_privilege(current_database(), 'CREATE')").Scan(&create); err != nil {
		return info, st, cs, err
	}
	for _, t := range tgts {
		var owner bool
		var objects int
		err = conn.QueryRow(ctx, `
SELECT pg_has_role(current_user, n.nspowner, 'USAGE'),
       (SELECT count(*)::int FROM pg_class c WHERE c.relnamespace = n.oid
          AND c.relkind IN ('r', 'p', 'v', 'm', 'S', 'f'))
FROM pg_namespace n WHERE n.nspname = $1`, t).Scan(&owner, &objects)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			if create {
				cs.add(CheckOK, "Schema %q does not exist yet; it will be created", t)
			} else {
				cs.add(CheckWarn, "Schema %q does not exist and login %q may not create schemas in %s", t, tgt.User, info.Database)
			}
		case err != nil:
			return info, st, cs, err
		default:
			st.SchemaExists = true
			st.Objects += objects
			if owner {
				cs.add(CheckOK, "Schema %q exists (%d objects); everything in it will be dropped and rebuilt", t, objects)
			} else {
				cs.add(CheckWarn, "Login %q does not own schema %q, so it cannot drop and rebuild it", tgt.User, t)
			}
		}
	}

	// DROP SCHEMA ... CASCADE also removes what other schemas build on the target
	if st.SchemaExists {
		ext, err := ExternalObjects(ctx, conn, tgts)
		if err != nil {
			return info, st, cs, fmt.Errorf("objects in other schemas: %w", err)
		}
		st.External = ext
		if len(ext) > 0 {
			cs.add(CheckWarn, "%d object(s) in other schemas depend on the target and would be dropped by DROP SCHEMA ... CASCADE:\n%s",
				len(ext), listShort(ext, 10))
		}
	}

	// Objects in the target get the source login user as owner.
	var roleExists, canSet bool
	if err := conn.QueryRow(ctx, roleSetSQL(info.VersionNum), src.User).Scan(&roleExists, &canSet); err != nil {
		return info, st, cs, err
	}
	switch {
	case !roleExists:
		cs.add(CheckWarn, "Role %q (the source login) does not exist on the target server: object owners cannot be set", src.User)
	case !canSet:
		cs.add(CheckWarn, "Login %q may not make role %q the owner of objects", tgt.User, src.User)
	default:
		cs.add(CheckOK, "Objects will be owned by %q (the source login)", src.User)
	}
	return info, st, cs, nil
}

// ---------------------------------------------------------------- catalog

// ReadCatalog reads tables, columns, keys and foreign keys of one schema.
func ReadCatalog(ctx context.Context, conn *pgx.Conn, schema string, progress func(string)) (*Catalog, error) {
	c := &Catalog{Schema: schema, Schemas: []string{schema}, Tables: map[string]*Table{}}

	progress("Reading tables...")
	rows, err := conn.Query(ctx, sqlTables, schema)
	if err != nil {
		return nil, fmt.Errorf("tables: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		t := &Table{}
		if err := rows.Scan(&t.Name, &t.Rows, &t.Partitioned); err != nil {
			return nil, err
		}
		t.RowsKnown = t.Rows >= 0
		t.Schema, t.Rel = schema, t.Name
		c.Tables[t.Name] = t
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("tables: %w", err)
	}

	progress("Reading columns...")
	rows, err = conn.Query(ctx, sqlColumns, schema)
	if err != nil {
		return nil, fmt.Errorf("columns: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var tn string
		var col Column
		if err := rows.Scan(&tn, &col.Name, &col.Type, &col.NotNull, &col.Generated); err != nil {
			return nil, err
		}
		if t := c.Tables[tn]; t != nil {
			t.Columns = append(t.Columns, col)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("columns: %w", err)
	}

	progress("Reading primary keys...")
	rows, err = conn.Query(ctx, sqlPrimaryKeys, schema)
	if err != nil {
		return nil, fmt.Errorf("primary keys: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var tn string
		var cols []string
		if err := rows.Scan(&tn, &cols); err != nil {
			return nil, err
		}
		if t := c.Tables[tn]; t != nil {
			t.PK = cols
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("primary keys: %w", err)
	}

	progress("Reading unique keys...")
	rows, err = conn.Query(ctx, sqlUniqueKeys, schema)
	if err != nil {
		return nil, fmt.Errorf("unique keys: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var tn string
		var cols []string
		if err := rows.Scan(&tn, &cols); err != nil {
			return nil, err
		}
		if t := c.Tables[tn]; t != nil {
			t.UniqueKeys = append(t.UniqueKeys, cols)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("unique keys: %w", err)
	}

	progress("Reading foreign keys...")
	var version int
	if err := conn.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&version); err != nil {
		return nil, fmt.Errorf("server version: %w", err)
	}
	rows, err = conn.Query(ctx, foreignKeysSQL(version), schema)
	if err != nil {
		return nil, fmt.Errorf("foreign keys: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		f := &FK{}
		if err := rows.Scan(&f.Name, &f.Child, &f.ChildCols, &f.ParentSchema, &f.Parent, &f.ParentCols,
			&f.Required, &f.OnDelete, &f.Deferrable, &f.Enforced, &f.Temporal); err != nil {
			return nil, err
		}
		c.FKs = append(c.FKs, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("foreign keys: %w", err)
	}

	// Tables that were never analyzed have no estimate: count them, but give up
	// after a few seconds so a huge table cannot block the tool.
	for _, t := range c.Tables {
		if t.RowsKnown {
			continue
		}
		progress("Counting rows in " + t.Name + "...")
		if n, err := countRows(ctx, conn, schema, t.Name); err == nil {
			t.Rows, t.RowsKnown = n, true
		}
	}

	c.link()
	return c, nil
}

// SchemaInfo describes a schema for the schema picker.
type SchemaInfo struct {
	Name   string
	Tables int
	Links  []string // schemas it has foreign keys with (either direction)
}

// ListSchemas lists the user schemas of the database with their table count and
// the schemas they are linked to by foreign keys.
func ListSchemas(ctx context.Context, conn *pgx.Conn) ([]SchemaInfo, error) {
	rows, err := conn.Query(ctx, `
SELECT n.nspname::text,
       count(c.oid) FILTER (WHERE c.relkind IN ('r', 'p') AND NOT c.relispartition)::int
FROM pg_namespace n
LEFT JOIN pg_class c ON c.relnamespace = n.oid
WHERE n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema'
GROUP BY 1 ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	var out []SchemaInfo
	idx := map[string]int{}
	for rows.Next() {
		var si SchemaInfo
		if err := rows.Scan(&si.Name, &si.Tables); err != nil {
			rows.Close()
			return nil, err
		}
		idx[si.Name] = len(out)
		out = append(out, si)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = conn.Query(ctx, `
SELECT DISTINCT cn.nspname::text, pn.nspname::text
FROM pg_constraint con
JOIN pg_class cc ON cc.oid = con.conrelid JOIN pg_namespace cn ON cn.oid = cc.relnamespace
JOIN pg_class pc ON pc.oid = con.confrelid JOIN pg_namespace pn ON pn.oid = pc.relnamespace
WHERE con.contype = 'f' AND cn.nspname <> pn.nspname`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err != nil {
			return nil, err
		}
		ia, okA := idx[a]
		ib, okB := idx[b]
		if !okA || !okB {
			continue
		}
		if !contains(out[ia].Links, b) {
			out[ia].Links = append(out[ia].Links, b)
		}
		if !contains(out[ib].Links, a) {
			out[ib].Links = append(out[ib].Links, a)
		}
	}
	for i := range out {
		sort.Strings(out[i].Links)
	}
	return out, rows.Err()
}

// ReadCatalogs reads several schemas into one catalog (see MergeCatalogs).
func ReadCatalogs(ctx context.Context, conn *pgx.Conn, schemas []string, progress func(string)) (*Catalog, error) {
	var cats []*Catalog
	for _, s := range schemas {
		say := progress
		if len(schemas) > 1 {
			say = func(m string) { progress(s + ": " + m) }
		}
		c, err := ReadCatalog(ctx, conn, s, say)
		if err != nil {
			return nil, fmt.Errorf("schema %s: %w", s, err)
		}
		cats = append(cats, c)
	}
	return MergeCatalogs(cats), nil
}

func countRows(ctx context.Context, conn *pgx.Conn, schema, table string) (int64, error) {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '5s'"); err != nil {
		return 0, err
	}
	var n int64
	err = tx.QueryRow(ctx, "SELECT count(*) FROM "+pgx.Identifier{schema, table}.Sanitize()).Scan(&n)
	return n, err
}

// OrphanResult is the outcome of counting orphans for one virtual FK.
type OrphanResult struct {
	Orphans, Total int64
	Err            error
}

func (r OrphanResult) String() string {
	if r.Err != nil {
		return "error"
	}
	return fmt.Sprintf("%s of %s", fmtCount(r.Orphans), fmtCount(r.Total))
}

// CountOrphans runs OrphanSQL in a READ ONLY transaction (the condition is user SQL).
func CountOrphans(ctx context.Context, conn *pgx.Conn, cat *Catalog, v VirtualFK) OrphanResult {
	var r OrphanResult
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return OrphanResult{Err: err}
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '60s'"); err != nil {
		return OrphanResult{Err: err}
	}
	r.Err = tx.QueryRow(ctx, OrphanSQL(cat, v)).Scan(&r.Orphans, &r.Total)
	return r
}

// ---------------------------------------------------------------- selection

// pgRunner runs the selection SQL inside one transaction.
type pgRunner struct{ tx pgx.Tx }

// Explain returns the plan of sql without running it (EXPLAIN, no ANALYZE).
func (r pgRunner) Explain(ctx context.Context, sql string) (string, error) {
	rows, err := r.tx.Query(ctx, "EXPLAIN "+sql)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			return "", err
		}
		lines = append(lines, l)
	}
	return strings.Join(lines, "\n"), rows.Err()
}

func (r pgRunner) Exec(ctx context.Context, sql string) (int64, error) {
	tag, err := r.tx.Exec(ctx, sql)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (r pgRunner) QueryInts(ctx context.Context, sql string) ([]int64, error) {
	rows, err := r.tx.Query(ctx, sql)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, errors.New("query returned no row")
	}
	vals, err := rows.Values()
	if err != nil {
		return nil, err
	}
	out := make([]int64, len(vals))
	for i, v := range vals {
		switch n := v.(type) {
		case int64:
			out[i] = n
		case int32:
			out[i] = int64(n)
		case int16:
			out[i] = int64(n)
		case nil:
		default:
			return nil, fmt.Errorf("unexpected value %T in count query", v)
		}
	}
	rows.Close()
	return out, rows.Err()
}

// SelectionSettings are applied to the source session of a selection.
var SelectionSettings = []string{
	"SET temp_buffers = '1GB'",
	"SET work_mem = '256MB'",
}

// SourceSession is an open selection on the source: the temporary key tables
// and the read-only snapshot stay open, so the data copy reads exactly the
// selected rows of that snapshot.
type SourceSession struct {
	conn *pgx.Conn
	tx   pgx.Tx
	X    *Selector
	Res  *SelectionResult
}

// OpenSelection runs the selection. The key tables are temporary tables, created
// before the snapshot starts (PostgreSQL allows no CREATE in a read-only
// transaction); they disappear when the session is closed.
//
// tr may set up objects for the data copy in the same session (masking
// functions and the Build key, see mask.go); nil for a selection only.
func OpenSelection(ctx context.Context, src ConnSettings, x *Selector, tr Transformer) (*SourceSession, error) {
	conn, err := connect(ctx, src)
	if err != nil {
		return nil, err
	}
	// More memory for this session only (no special rights needed): the key
	// tables are temporary tables, which use temp_buffers (default 8MB), and the
	// selection joins and DISTINCTs use work_mem (default 4MB). temp_buffers must
	// be set before the first temporary table is used.
	settings := append(append([]string{}, SelectionSettings...), x.CreateStatements()...)
	for _, s := range settings {
		if _, err := conn.Exec(ctx, s); err != nil {
			conn.Close(context.Background())
			return nil, fmt.Errorf("%s: %w", s, err)
		}
	}
	if ss, ok := tr.(SessionSetup); ok && ss.Active() {
		if err := setupMasking(ctx, conn, ss); err != nil {
			conn.Close(context.Background())
			return nil, err
		}
	}
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		conn.Close(context.Background())
		return nil, err
	}
	res, err := x.Run(ctx, pgRunner{tx})
	if err != nil {
		tx.Rollback(context.Background())
		conn.Close(context.Background())
		return nil, err
	}
	return &SourceSession{conn: conn, tx: tx, X: x, Res: res}, nil
}

// setupMasking creates the masking functions in the session and loads the key.
func setupMasking(ctx context.Context, conn *pgx.Conn, ss SessionSetup) error {
	for _, s := range ss.SetupSQL() {
		if _, err := conn.Exec(ctx, s); err != nil {
			return fmt.Errorf("masking setup: %s: %w", firstLine(s), err)
		}
	}
	// The key goes in as COPY data: never part of a statement text or a log.
	q, data := ss.KeyCopy()
	if _, err := conn.PgConn().CopyFrom(ctx, strings.NewReader(data), q); err != nil {
		return fmt.Errorf("masking setup: loading the key: %w", err)
	}
	return nil
}

// PreviewColumn holds original / masked pairs of one column.
type PreviewColumn struct {
	ID, Method string
	Pairs      [][2]string
}

// MaskPreview reads a few rows of the given masked columns ("table.column") on
// the source (read-only) and returns the original and the masked values. m has
// its own random key, so the values differ from every Build.
func MaskPreview(ctx context.Context, src ConnSettings, m *Masker, ids []string, n int) ([]PreviewColumn, error) {
	conn, err := connect(ctx, src)
	if err != nil {
		return nil, err
	}
	defer conn.Close(context.Background())
	if err := setupMasking(ctx, conn, m); err != nil {
		return nil, err
	}
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '60s'"); err != nil {
		return nil, err
	}
	byTable := map[string][]string{}
	var tables []string
	for _, id := range ids {
		t, c := splitID(id)
		if byTable[t] == nil {
			tables = append(tables, t)
		}
		byTable[t] = append(byTable[t], c)
	}
	var out []PreviewColumn
	for _, t := range tables {
		cols := byTable[t]
		rows, err := tx.Query(ctx, m.PreviewSQL(t, cols, n))
		if err != nil {
			return nil, fmt.Errorf("preview %s: %w", t, err)
		}
		res := make([]PreviewColumn, len(cols))
		for i, c := range cols {
			res[i] = PreviewColumn{ID: t + "." + c, Method: m.Lookup(t + "." + c).Method}
		}
		for rows.Next() {
			vals, err := rows.Values()
			if err != nil {
				rows.Close()
				return nil, err
			}
			for i := range cols {
				res[i].Pairs = append(res[i].Pairs, [2]string{previewText(vals[2*i]), previewText(vals[2*i+1])})
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("preview %s: %w", t, err)
		}
		out = append(out, res...)
	}
	return out, nil
}

func previewText(v any) string {
	if v == nil {
		return "NULL"
	}
	return fmt.Sprint(v)
}

func (s *SourceSession) Close() {
	s.tx.Rollback(context.Background())
	s.conn.Close(context.Background())
}

// RunSelection only calculates the selection (Calculate / Preview).
func RunSelection(ctx context.Context, src ConnSettings, x *Selector) (*SelectionResult, error) {
	s, err := OpenSelection(ctx, src, x, nil)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	return s.Res, nil
}

// CopyTable streams the selected rows of one table into the target transaction:
// COPY ... TO STDOUT on the source, through a pipe, COPY ... FROM STDIN on the
// target (text format, so types are converted by name, not by OID).
func (s *SourceSession) CopyTable(ctx context.Context, tgtTx pgx.Tx, tgtTable, table string, tr Transformer) (int64, error) {
	if !dlogActive() {
		return s.copyTable(ctx, tgtTx, tgtTable, table, tr, nil)
	}
	// detailed log: start, progress every 10 seconds, end with rows/s and bytes
	var bytesSent atomic.Int64
	t0 := time.Now()
	masked := ""
	if n := maskedColumnCount(tr, table); n > 0 {
		masked = fmt.Sprintf(", %d masked column(s)", n)
	}
	dlogf("progress", table, "copy started%s", masked)
	s.logCopyPlan(ctx, table, tr)
	stop := make(chan struct{})
	go func() {
		tick := time.NewTicker(10 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				b := bytesSent.Load()
				dlog("progress", table, time.Since(t0), -1, fmt.Sprintf("copying: %s sent (%s/s)",
					fmtBytes(b), fmtBytes(int64(float64(b)/time.Since(t0).Seconds()))))
			}
		}
	}()
	n, err := s.copyTable(ctx, tgtTx, tgtTable, table, tr, &bytesSent)
	close(stop)
	d := time.Since(t0)
	if err != nil {
		dlog("copy", table, d, -1, "failed: "+err.Error())
		return n, err
	}
	rate := ""
	if d > 0 {
		rate = fmt.Sprintf("%s rows/s, ", fmtCount(int64(float64(n)/d.Seconds())))
	}
	dlog("copy", table, d, n, fmt.Sprintf("%s%s sent%s", rate, fmtBytes(bytesSent.Load()), masked))
	return n, nil
}

// logCopyPlan writes the plan of the copy statement of a large table to the
// detailed log (to see whether PostgreSQL reads the whole table or looks up the
// selected keys). In a savepoint: an error must not end the snapshot.
func (s *SourceSession) logCopyPlan(ctx context.Context, table string, tr Transformer) {
	t := s.X.cat.Tables[table]
	if t == nil || t.Rows <= explainAbove {
		return
	}
	t0 := time.Now()
	if _, err := s.tx.Exec(ctx, "SAVEPOINT ptb_plan"); err != nil {
		return
	}
	plan, err := pgRunner{s.tx}.Explain(ctx, s.X.CopySelectSQL(table, tr))
	if err != nil {
		s.tx.Exec(ctx, "ROLLBACK TO SAVEPOINT ptb_plan")
		dlogf("plan", table, "EXPLAIN of the copy failed: %v", err)
		return
	}
	s.tx.Exec(ctx, "RELEASE SAVEPOINT ptb_plan")
	dlog("plan", table, time.Since(t0), -1, fmt.Sprintf("plan of the copy (%s source rows, statistics), chosen before it ran:\n%s",
		fmtCount(t.Rows), plan))
}

// maskedColumnCount: the masked columns of a table (for the detailed log).
func maskedColumnCount(tr Transformer, table string) int {
	m, ok := tr.(*Masker)
	if !ok || m == nil {
		return 0
	}
	n := 0
	for _, c := range m.Columns {
		if c.Table == table && c.Status == MaskMasked {
			n++
		}
	}
	return n
}

// countingReader counts the bytes that pass (the COPY data sent to the target).
type countingReader struct {
	r io.Reader
	n *atomic.Int64
}

func (c countingReader) Read(p []byte) (int, error) {
	k, err := c.r.Read(p)
	c.n.Add(int64(k))
	return k, err
}

func fmtBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f kB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

func (s *SourceSession) copyTable(ctx context.Context, tgtTx pgx.Tx, tgtTable, table string, tr Transformer, counted *atomic.Int64) (int64, error) {
	pr, pw := io.Pipe()
	var w io.Writer = pw
	var lf *lineFilter
	if f := tr.RowFilter(table); f != nil {
		lf = &lineFilter{w: pw, f: f}
		w = lf
	}
	srcErr := make(chan error, 1)
	go func() {
		_, err := s.conn.PgConn().CopyTo(ctx, w, "COPY ("+s.X.CopySelectSQL(table, tr)+") TO STDOUT")
		if err == nil && lf != nil {
			err = lf.flush()
		}
		pw.CloseWithError(err) // nil: the target sees the end of the data
		srcErr <- err
	}()
	var in io.Reader = pr
	if counted != nil {
		in = countingReader{pr, counted}
	}
	tag, err := tgtTx.Conn().PgConn().CopyFrom(ctx, in, CopyInSQL(tgtTable, s.X.CopyColumns(table)))
	if err != nil {
		pr.CloseWithError(err) // stops the source side
		<-srcErr
		return 0, fmt.Errorf("copying %s into the target: %w", table, err)
	}
	if err := <-srcErr; err != nil {
		return 0, fmt.Errorf("reading %s from the source: %w", table, err)
	}
	return tag.RowsAffected(), nil
}

// lineFilter applies a row filter to COPY text data (one row per line).
type lineFilter struct {
	w   io.Writer
	f   func([]byte) []byte
	buf []byte
}

func (l *lineFilter) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		line := l.f(l.buf[:i])
		if _, err := l.w.Write(append(line, '\n')); err != nil {
			return 0, err
		}
		l.buf = l.buf[i+1:]
	}
}

func (l *lineFilter) flush() error {
	if len(l.buf) == 0 {
		return nil
	}
	_, err := l.w.Write(l.f(l.buf))
	l.buf = nil
	return err
}

// BuildWithData runs the selection on the source, then rebuilds the target and
// copies the selected rows into it, all in one target transaction.
//
// guard (nil: none) holds what was checked before: the Build's source session and
// target transaction are checked against it before anything is changed.
func BuildWithData(ctx context.Context, src, tgt ConnSettings, plan *StructurePlan, x *Selector, tr Transformer,
	guard *BuildGuard, progress func(string)) (*BuildReport, *SelectionResult, error) {
	// The target first: its transaction takes the locks and checks the target
	// before the source is loaded, so a second Build into the same schemas (or a
	// target that is not allowed) stops at once instead of after the selection.
	// The checks run once more right before the DROP (ExecutePlan).
	tconn, tx, err := openTargetTx(ctx, tgt)
	if err != nil {
		return nil, nil, err
	}
	defer tconn.Close(context.Background())
	defer tx.Rollback(context.Background()) // no-op after commit
	progress("Locking the target schemas...")
	if _, err := tx.Exec(ctx, buildLockSQL(plan.TargetSchemas())); err != nil {
		return nil, nil, errors.New(pgMessage(err))
	}
	if err := guard.checkTarget(ctx, tx, plan.TargetSchemas()); err != nil {
		return nil, nil, err
	}

	progress("Selecting rows on the source...")
	sess, err := OpenSelection(ctx, src, x, tr)
	if err != nil {
		return nil, nil, err
	}
	defer sess.Close()
	if err := guard.checkSource(ctx, sess.tx); err != nil {
		return nil, sess.Res, err
	}
	var copies []CopyTime
	load := func(ctx context.Context, tx TxExec) error {
		ptx := tx.(pgTx).tx
		for i, n := range x.Order {
			want := sess.Res.Tables[n].Selected()
			progress(fmt.Sprintf("Copying %d/%d: %s (%s rows)", i+1, len(x.Order), n, fmtCount(want)))
			t0 := time.Now()
			got, err := sess.CopyTable(ctx, ptx, plan.TargetTable(x.cat, n), n, tr)
			if err != nil {
				return err
			}
			d := time.Since(t0)
			copies = append(copies, CopyTime{Table: n, Rows: got, D: d})
			if d >= SlowAfter && x.slowLog != nil {
				x.slowLog(fmt.Sprintf("copy %s: %s (%s rows)", n, d.Round(100*time.Millisecond), fmtCount(got)))
			}
			if got != want {
				return fmt.Errorf("%s: %d rows copied, %d were selected", n, got, want)
			}
		}
		return nil
	}
	rep, err := buildInTx(ctx, tx, plan, load, guard, progress)
	if rep != nil {
		rep.Copies = copies
	}
	return rep, sess.Res, err
}

// ---------------------------------------------------------------- structure

// pgJSON returns query results as JSON (used to read the structure).
type pgJSON struct{ conn *pgx.Conn }

func (q pgJSON) QueryJSON(ctx context.Context, sql string) ([]byte, error) {
	var s string
	err := q.conn.QueryRow(ctx, "SELECT coalesce(json_agg(t), '[]')::text FROM ("+sql+") t").Scan(&s)
	return []byte(s), err
}

// ReadStructurePlan reads the source structure and generates the target DDL.
// With several schemas, src.Schema and tgtSchema list them in the same order;
// every schema gets its own plan (references between the schemas are pointed
// to the matching target schema) and the plans are merged.
// structOnly are the Structure only tables (created without rows).
func ReadStructurePlan(ctx context.Context, src ConnSettings, version int, tgtSchema, owner string, ignored, structOnly []string) (*StructurePlan, error) {
	srcs, tgts := src.SchemaList(), splitSchemas(tgtSchema)
	if len(srcs) != len(tgts) {
		return nil, fmt.Errorf("%d source schemas but %d target schemas", len(srcs), len(tgts))
	}
	conn, err := connect(ctx, src)
	if err != nil {
		return nil, err
	}
	defer conn.Close(context.Background())
	schemaMap := map[string]string{}
	for i, s := range srcs {
		schemaMap[s] = tgts[i]
	}
	// ignored and Structure only tables per schema ("schema.table" with several schemas)
	perSchema := func(names []string) map[string][]string {
		out := map[string][]string{}
		for _, n := range names {
			s, t := srcs[0], n
			if len(srcs) > 1 {
				s, t = splitID(n)
			}
			out[s] = append(out[s], t)
		}
		return out
	}
	ign, str := perSchema(ignored), perSchema(structOnly)
	var plans []*StructurePlan
	for i, s := range srcs {
		// With the source schema on the search_path, PostgreSQL writes references to
		// its own objects without the schema name.
		if _, err := conn.Exec(ctx, "SELECT set_config('search_path', $1, false)", quoteIdent(s)); err != nil {
			return nil, err
		}
		p, err := BuildStructurePlanMulti(ctx, pgJSON{conn}, s, tgts[i], owner, ign[s], version, schemaMap, ign, str)
		if err != nil {
			if len(srcs) > 1 {
				err = fmt.Errorf("schema %s: %w", s, err)
			}
			return nil, err
		}
		plans = append(plans, p)
	}
	return MergePlans(plans), nil
}

type pgTx struct{ tx pgx.Tx }

func (t pgTx) Exec(ctx context.Context, sql string) error {
	_, err := t.tx.Exec(ctx, sql)
	return err
}

// BuildTarget rebuilds the target schema in one transaction: on an error or a
// cancel nothing changes in the target.
func BuildTarget(ctx context.Context, tgt ConnSettings, plan *StructurePlan, load Loader, guard *BuildGuard, progress func(string)) (*BuildReport, error) {
	conn, tx, err := openTargetTx(ctx, tgt)
	if err != nil {
		return nil, err
	}
	defer conn.Close(context.Background())
	defer tx.Rollback(context.Background()) // no-op after commit
	return buildInTx(ctx, tx, plan, load, guard, progress)
}

// openTargetTx opens the Build transaction on the target. It may stay open while
// the source is read: a server-side idle-in-transaction timeout must not end it.
func openTargetTx(ctx context.Context, tgt ConnSettings) (*pgx.Conn, pgx.Tx, error) {
	conn, err := connect(ctx, tgt)
	if err != nil {
		return nil, nil, err
	}
	tx, err := conn.Begin(ctx)
	if err == nil {
		_, err = tx.Exec(ctx, "SET LOCAL idle_in_transaction_session_timeout = 0")
	}
	if err != nil {
		conn.Close(context.Background())
		return nil, nil, err
	}
	return conn, tx, nil
}

// buildInTx rebuilds the target in the open transaction and commits it.
func buildInTx(ctx context.Context, tx pgx.Tx, plan *StructurePlan, load Loader, guard *BuildGuard, progress func(string)) (*BuildReport, error) {
	var check func(ctx context.Context) error
	if guard != nil {
		check = func(ctx context.Context) error { return guard.checkTarget(ctx, tx, plan.TargetSchemas()) }
	}
	rep, err := ExecutePlan(ctx, pgTx{tx}, plan, load, check, progress)
	if err != nil {
		return rep, err
	}
	progress("Committing...")
	return rep, tx.Commit(ctx)
}

// ---------------------------------------------------------------- masking detection

// SampleReport says which tables content detection sampled and which it
// skipped, and why.
type SampleReport struct {
	Sampled int
	Ignored []string          // class Ignore: not copied, so not sampled
	Empty   []string          // 0 rows according to the statistics
	Failed  map[string]string // table -> error (e.g. statement timeout): skipped
}

// NotSampled lists every table that was not sampled.
func (r SampleReport) NotSampled() map[string]bool {
	out := map[string]bool{}
	for _, t := range r.Ignored {
		out[t] = true
	}
	for _, t := range r.Empty {
		out[t] = true
	}
	for t := range r.Failed {
		out[t] = true
	}
	return out
}

// SampleColumns reads up to limit values of every text and number column on the
// source (read-only), for content detection. The values are only used to count
// matches; they are not kept. Tables for which ignored returns true are skipped,
// and so are tables with 0 rows according to the statistics (an analyzed table
// or an exact count; "unknown" is sampled). Each table has a savepoint: a table
// that fails (e.g. the 60-second statement timeout on very large values) is
// skipped and reported, the others are still sampled.
func SampleColumns(ctx context.Context, src ConnSettings, cat *Catalog, limit, textChars int, ignored func(string) bool,
	progress func(string)) (map[string][]string, SampleReport, error) {
	rep := SampleReport{Failed: map[string]string{}}
	conn, err := connect(ctx, src)
	if err != nil {
		return nil, rep, err
	}
	defer conn.Close(context.Background())
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, rep, err
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '60s'"); err != nil {
		return nil, rep, err
	}
	out := map[string][]string{}
	for i, tn := range cat.Names {
		if err := ctx.Err(); err != nil {
			return nil, rep, err
		}
		t := cat.Tables[tn]
		var cols []string
		for _, c := range t.Columns {
			if c.Generated == "" && SampleFamilies(typeFamilyOf(c.Type)) {
				cols = append(cols, c.Name)
			}
		}
		if len(cols) == 0 {
			continue
		}
		if ignored != nil && ignored(tn) {
			rep.Ignored = append(rep.Ignored, tn)
			continue
		}
		if t.RowsKnown && t.Rows == 0 {
			rep.Empty = append(rep.Empty, tn)
			continue
		}
		progress(fmt.Sprintf("Sampling %d/%d: %s", i+1, len(cat.Names), tn))
		t0 := time.Now()
		got, err := sampleTable(ctx, tx, SampleSQL(cat, t, cols, limit, textChars), tn, cols)
		if err != nil {
			dlog("detect", tn, time.Since(t0), -1, fmt.Sprintf("%d column(s), skipped: %v", len(cols), err))
			if ctx.Err() != nil {
				return nil, rep, ctx.Err()
			}
			rep.Failed[tn] = err.Error()
			continue
		}
		n := 0
		for id, vals := range got {
			out[id] = vals
			n = max(n, len(vals))
		}
		dlog("detect", tn, time.Since(t0), int64(n), fmt.Sprintf("%d column(s) sampled", len(cols)))
		rep.Sampled++
	}
	return out, rep, nil
}

// sampleTable runs one sample query in a savepoint, so an error does not end
// the transaction for the other tables.
func sampleTable(ctx context.Context, tx pgx.Tx, sql, tn string, cols []string) (map[string][]string, error) {
	if _, err := tx.Exec(ctx, "SAVEPOINT ptb_sample"); err != nil {
		return nil, err
	}
	out := map[string][]string{}
	err := func() error {
		rows, err := tx.Query(ctx, sql)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			vals, err := rows.Values()
			if err != nil {
				return err
			}
			for j, v := range vals {
				if s, ok := v.(string); ok {
					out[tn+"."+cols[j]] = append(out[tn+"."+cols[j]], s)
				}
			}
		}
		return rows.Err()
	}()
	if err != nil {
		if _, rerr := tx.Exec(context.Background(), "ROLLBACK TO SAVEPOINT ptb_sample"); rerr != nil {
			return nil, fmt.Errorf("%v (and the rollback to the savepoint failed: %v)", err, rerr)
		}
		return nil, err
	}
	_, err = tx.Exec(ctx, "RELEASE SAVEPOINT ptb_sample")
	return out, err
}
