package main

// The safety of the target (review findings SEC-002, SEC-003, BUG-002 of 2026-12):
//
//   - identity: which cluster and database a connection really reaches, from the
//     cluster's system_identifier (stable across restarts, kept by a promoted
//     standby) and the database OID, not from the server's start time;
//   - the environment label a DBA can put on a database
//     (ALTER DATABASE x SET pgtestbuilder.environment = 'production');
//   - the objects in other schemas that DROP SCHEMA ... CASCADE would remove;
//   - targets.json: the registered test targets, when an administrator keeps one;
//   - the guard: all of this checked again inside the Build transaction, on the
//     Build's own connections, right before the first destructive statement.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// pgMessage is the message of a database error, without severity and SQLSTATE.
func pgMessage(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Message
	}
	return err.Error()
}

// queryRower is a connection or a transaction.
type queryRower interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// envSetting is the database setting a DBA may use to label a database.
const envSetting = "pgtestbuilder.environment"

// serverInfoSQL identifies the server and the database. pg_control_system() is
// only called (in a second query) when the login may run it: a refused call would
// abort a transaction, and the check must also run inside the Build transaction.
const serverInfoSQL = `
SELECT current_setting('server_version_num')::int,
       current_setting('server_version'),
       version(),
       current_database()::text,
       has_function_privilege('pg_catalog.pg_control_system()', 'EXECUTE'),
       (SELECT oid::bigint FROM pg_database WHERE datname = current_database()),
       coalesce(current_setting('` + envSetting + `', true), ''),
       (SELECT rolsuper FROM pg_roles WHERE rolname = current_user)`

const systemIDSQL = `SELECT system_identifier::text FROM pg_catalog.pg_control_system()`

func serverInfo(ctx context.Context, q queryRower) (ServerInfo, error) {
	var s ServerInfo
	var mayControl bool
	err := q.QueryRow(ctx, serverInfoSQL).
		Scan(&s.VersionNum, &s.Version, &s.Product, &s.Database, &mayControl, &s.DatabaseOID, &s.Environment, &s.Superuser)
	s.Product = productName(s.Product, s.Version)
	s.Environment = strings.TrimSpace(s.Environment)
	if err == nil && mayControl {
		err = q.QueryRow(ctx, systemIDSQL).Scan(&s.SystemID)
	}
	return s, err
}

// Known: the cluster could be identified.
func (s ServerInfo) Known() bool { return s.SystemID != "" && s.DatabaseOID != 0 }

// Identity is the cluster and database, e.g. "cluster 7715172477217608951, database nibble (oid 16384)".
func (s ServerInfo) Identity() string {
	if !s.Known() {
		return fmt.Sprintf("database %s (cluster not identifiable: no right to pg_control_system())", s.Database)
	}
	return fmt.Sprintf("cluster %s, database %s (oid %d)", s.SystemID, s.Database, s.DatabaseOID)
}

// IdentityText adds the environment label, for the checks and the audit report.
func (s ServerInfo) IdentityText() string {
	if s.Environment == "" {
		return s.Identity()
	}
	return s.Identity() + ", environment " + s.Environment
}

// Production: the DBA labelled the database as production.
func (s ServerInfo) Production() bool {
	return strings.EqualFold(s.Environment, "production") || strings.EqualFold(s.Environment, "prod")
}

// sameDatabase compares two identities. When either cluster is unknown the
// answer is "maybe": the caller must then act as if it is the same database.
func sameDatabase(a, b ServerInfo) (same, known bool) {
	if !a.Known() || !b.Known() {
		return false, false
	}
	return a.SystemID == b.SystemID && a.DatabaseOID == b.DatabaseOID, true
}

// sameIdentity: b is the database that was checked as a (for the guard).
func sameIdentity(checked, now ServerInfo) error {
	if checked.Known() || now.Known() {
		if same, known := sameDatabase(checked, now); !known || !same {
			return fmt.Errorf("the connection now reaches %s, but %s was checked", now.Identity(), checked.Identity())
		}
		return nil
	}
	// neither cluster is known: compare what is visible
	if checked.Database != now.Database || checked.VersionNum != now.VersionNum {
		return fmt.Errorf("the connection now reaches database %s (PostgreSQL %s), but database %s (PostgreSQL %s) was checked",
			now.Database, now.Version, checked.Database, checked.Version)
	}
	return nil
}

// ---------------------------------------------------------------- objects in other schemas

// externalSQL finds the objects outside the given schemas that DROP SCHEMA ...
// CASCADE of those schemas would remove: everything that depends (normal, auto,
// internal, partition) on an object in them, followed further, and the object a
// found internal part belongs to (the view behind its rewrite rule). Parts that
// are listed through their owner anyway are left out: view rules, row types of
// relations, array types, internal triggers of foreign keys.
const externalSQL = `
WITH RECURSIVE ns AS (
  SELECT oid FROM pg_namespace WHERE nspname = ANY($1)
), dep(classid, objid, objsubid) AS (
  SELECT d.classid, d.objid, d.objsubid
  FROM pg_depend d
  WHERE d.refclassid = 'pg_namespace'::regclass AND d.refobjid IN (SELECT oid FROM ns)
UNION
  SELECT CASE WHEN d.refclassid = dep.classid AND d.refobjid = dep.objid THEN d.classid ELSE d.refclassid END,
         CASE WHEN d.refclassid = dep.classid AND d.refobjid = dep.objid THEN d.objid ELSE d.refobjid END,
         CASE WHEN d.refclassid = dep.classid AND d.refobjid = dep.objid THEN d.objsubid ELSE 0 END
  FROM pg_depend d JOIN dep
    ON (d.refclassid = dep.classid AND d.refobjid = dep.objid
        AND (dep.objsubid = 0 OR d.refobjsubid = dep.objsubid)
        AND d.deptype IN ('n', 'a', 'i', 'P', 'S'))
    OR (d.classid = dep.classid AND d.objid = dep.objid AND d.deptype = 'i')
)
SELECT DISTINCT i.type, o.schema, i.identity
FROM dep, LATERAL pg_identify_object(dep.classid, dep.objid, dep.objsubid) i,
     LATERAL (SELECT coalesce(i.schema, (
                SELECT n.nspname::text FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
                WHERE c.oid = CASE dep.classid
                  WHEN 'pg_attrdef'::regclass THEN (SELECT adrelid FROM pg_attrdef WHERE oid = dep.objid)
                  WHEN 'pg_trigger'::regclass THEN (SELECT tgrelid FROM pg_trigger WHERE oid = dep.objid)
                  WHEN 'pg_policy'::regclass THEN (SELECT polrelid FROM pg_policy WHERE oid = dep.objid)
                  WHEN 'pg_rewrite'::regclass THEN (SELECT ev_class FROM pg_rewrite WHERE oid = dep.objid)
                  END), '') AS schema) o
WHERE NOT (o.schema = ANY ($1))
  AND o.schema NOT LIKE 'pg\_toast%'
  AND NOT (dep.objsubid <> 0
           AND EXISTS (SELECT 1 FROM dep d2 WHERE d2.classid = dep.classid AND d2.objid = dep.objid AND d2.objsubid = 0))
  AND NOT (dep.classid = 'pg_rewrite'::regclass
           AND EXISTS (SELECT 1 FROM pg_rewrite r WHERE r.oid = dep.objid AND r.rulename = '_RETURN'))
  AND NOT (dep.classid = 'pg_type'::regclass
           AND EXISTS (SELECT 1 FROM pg_type t WHERE t.oid = dep.objid AND (t.typrelid <> 0 OR t.typelem <> 0 AND t.typcategory = 'A')))
  AND NOT (dep.classid = 'pg_trigger'::regclass
           AND EXISTS (SELECT 1 FROM pg_trigger g WHERE g.oid = dep.objid AND g.tgisinternal))
ORDER BY 2, 1, 3`

// ExternalObjects lists the objects outside schemas that dropping them would
// take along, as "kind identity", e.g. "view reporting.v_orders".
func ExternalObjects(ctx context.Context, q queryRower, schemas []string) ([]string, error) {
	rows, err := q.Query(ctx, externalSQL, schemas)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var kind, schema, ident string
		if err := rows.Scan(&kind, &schema, &ident); err != nil {
			return nil, err
		}
		out = append(out, kind+" "+ident)
	}
	return out, rows.Err()
}

// newExternal: the objects in now that were not in the confirmed list.
func newExternal(confirmed, now []string) []string {
	ok := map[string]bool{}
	for _, s := range confirmed {
		ok[s] = true
	}
	var out []string
	for _, s := range now {
		if !ok[s] {
			out = append(out, s)
		}
	}
	return out
}

// createUnique claims a file name: it creates base+ext, or base_2+ext, base_3+ext,
// ..., with "must not exist yet" (O_EXCL), so two runs in the same second never
// get the same name, also when they start at the very same moment. A name is
// also skipped when one of the other extensions (the files that go with it)
// exists. It gives the open file and the base that was used.
func createUnique(base, ext string, perm os.FileMode, others ...string) (*os.File, string, error) {
	for i := 1; i < 1000; i++ {
		b := base
		if i > 1 {
			b = fmt.Sprintf("%s_%d", base, i)
		}
		taken := false
		for _, o := range others {
			if _, err := os.Lstat(b + o); err == nil {
				taken = true
				break
			}
		}
		if taken {
			continue
		}
		if err := notALink(b + ext); err != nil {
			return nil, "", err
		}
		f, err := os.OpenFile(b+ext, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		return f, b, err
	}
	return nil, "", fmt.Errorf("no free file name for %s%s", base, ext)
}

// capFirst gives a message with a capital first letter, for a dialog where it
// starts a sentence (Go error texts start in lower case).
func capFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// listShort shows at most n items, and how many more there are.
func listShort(items []string, n int) string {
	if len(items) <= n {
		return strings.Join(items, "\n")
	}
	return strings.Join(items[:n], "\n") + fmt.Sprintf("\n... and %d more", len(items)-n)
}

// ---------------------------------------------------------------- targets.json

// TargetRegistry is targets.json in the data folder: the registered test targets.
// When the file exists, Build refuses every other target. It is kept by the
// administrator, not by pgTestBuilder.
type TargetRegistry struct {
	Path    string   `json:"-"`
	Allowed []string `json:"allowed"` // host:port/database/schema, * and ? as wildcards
}

const targetRegistryFile = "targets.json"

// loadTargetRegistry reads targets.json from dir: (nil, nil) when there is none.
// A file that cannot be read is an error: then no target is allowed.
func loadTargetRegistry(dir string) (*TargetRegistry, error) {
	p := filepath.Join(dir, targetRegistryFile)
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	r := &TargetRegistry{Path: p}
	if err := json.Unmarshal(b, r); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	for _, a := range r.Allowed {
		if _, err := path.Match(strings.ToLower(a), ""); err != nil {
			return nil, fmt.Errorf("%s: pattern %q: %w", p, a, err)
		}
	}
	return r, nil
}

// targetKey is host:port/database/schema of one target schema, as the patterns read it.
func targetKey(c ConnSettings, schema string) string {
	return strings.ToLower(strings.TrimSpace(c.Host)) + ":" + portOr5432(c.Port) + "/" + c.Database + "/" + schema
}

// Refused gives the target schemas the registry does not allow.
func (r *TargetRegistry) Refused(c ConnSettings) []string {
	if r == nil {
		return nil
	}
	var out []string
	for _, s := range c.SchemaList() {
		key := targetKey(c, s)
		ok := false
		for _, a := range r.Allowed {
			if m, _ := path.Match(strings.ToLower(a), strings.ToLower(key)); m {
				ok = true
				break
			}
		}
		if !ok {
			out = append(out, key)
		}
	}
	return out
}

// ---------------------------------------------------------------- the guard

// BuildGuard is what was checked and confirmed before the Build. Inside the Build
// transaction, before the first destructive statement, every point is checked
// again on the Build's own connections; any difference stops the Build with
// nothing changed.
type BuildGuard struct {
	Source, Target ServerInfo // identities at the source and target checks
	SrcSchemas     []string
	Tgt            ConnSettings
	Registry       *TargetRegistry // targets.json (nil: none)
	External       []string        // objects in other schemas the DBA accepted to drop
	DropReason     string          // why (typed in the window, or "--drop-dependents")
	DropBy         string          // OS user
}

// checkSource: the Build's source connection still reaches the checked source.
func (g *BuildGuard) checkSource(ctx context.Context, q queryRower) error {
	if g == nil {
		return nil
	}
	now, err := serverInfo(ctx, q)
	if err != nil {
		return fmt.Errorf("source identity: %w", err)
	}
	if err := sameIdentity(g.Source, now); err != nil {
		return fmt.Errorf("source: %w", err)
	}
	return nil
}

// checkTarget runs inside the Build transaction, before the DROP: the same
// database as checked, not the source, not production, registered, and no
// objects in other schemas beyond the ones the DBA accepted.
func (g *BuildGuard) checkTarget(ctx context.Context, q queryRower, tgtSchemas []string) error {
	if g == nil {
		return nil
	}
	now, err := serverInfo(ctx, q)
	if err != nil {
		return fmt.Errorf("target identity: %w", err)
	}
	if err := sameIdentity(g.Target, now); err != nil {
		return fmt.Errorf("target: %w", err)
	}
	if now.Production() {
		return fmt.Errorf("the target database is labelled %s (%s): pgTestBuilder does not build into it",
			now.Environment, envSetting)
	}
	if same, known := sameDatabase(g.Source, now); same || !known {
		for _, t := range tgtSchemas {
			if contains(g.SrcSchemas, t) {
				return fmt.Errorf("target schema %s is a source schema (%s): that would destroy the source",
					t, map[bool]string{true: "same database", false: "the databases cannot be told apart"}[known])
			}
		}
	}
	if bad := g.Registry.Refused(g.Tgt); len(bad) > 0 {
		return fmt.Errorf("not a registered test target in %s: %s", g.Registry.Path, strings.Join(bad, ", "))
	}
	ext, err := ExternalObjects(ctx, q, tgtSchemas)
	if err != nil {
		return fmt.Errorf("objects in other schemas: %w", err)
	}
	if extra := newExternal(g.External, ext); len(extra) > 0 {
		return &ExternalError{Objects: extra, Confirmed: len(g.External) > 0}
	}
	return nil
}

// dropDecision: the objects in other schemas the DBA accepted to drop, and why.
type dropDecision struct {
	Objects []string
	Reason  string
}

// ExternalError: objects in other schemas would be dropped that were not accepted.
type ExternalError struct {
	Objects   []string
	Confirmed bool // some were accepted, these are new since then
}

func (e *ExternalError) Error() string {
	what := "DROP SCHEMA ... CASCADE would also drop %d object(s) in other schemas"
	if e.Confirmed {
		what = "since the confirmation, %d more object(s) in other schemas depend on the target and would be dropped"
	}
	return fmt.Sprintf(what+":\n%s", len(e.Objects), listShort(e.Objects, 20))
}

// DropAudit is the line of the audit report on objects in other schemas.
func (g *BuildGuard) DropAudit() string {
	if g == nil || len(g.External) == 0 {
		return "none"
	}
	sorted := append([]string(nil), g.External...)
	sort.Strings(sorted)
	return fmt.Sprintf("%d dropped, accepted by %s (%s): %s", len(sorted), dash(g.DropBy), g.DropReason, strings.Join(sorted, "; "))
}
