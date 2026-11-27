package main

// Queries for the structure copy. "$S" is replaced by the schema name as a SQL
// literal. They run with search_path set to the source schema, so PostgreSQL
// writes references to objects of that schema without the schema name.
// Objects that belong to an extension are left out (outside the schema).

var ddlQueries = struct {
	Enums, Domains, Composites, Ranges, Functions, Sequences, SeqValues  string
	Tables, Columns, NotNulls, Constraints, Indexes, Views, ViewDeps     string
	Triggers, Rules, Policies, Statistics, Comments, Grants, Unsupported string
	IgnoredDeps, SchemaInfo                                              string
}{
	SchemaInfo: `
SELECT obj_description(n.oid, 'pg_namespace') AS comment
FROM pg_namespace n WHERE n.nspname = $S`,

	Enums: `
SELECT t.oid::bigint AS oid, t.typname AS name, array_agg(e.enumlabel ORDER BY e.enumsortorder) AS labels
FROM pg_type t
JOIN pg_namespace n ON n.oid = t.typnamespace
JOIN pg_enum e ON e.enumtypid = t.oid
WHERE n.nspname = $S AND ` + `NOT EXISTS (SELECT 1 FROM pg_depend xd WHERE xd.classid = 'pg_type'::regclass AND xd.objid = t.oid AND xd.deptype = 'e')
GROUP BY t.oid, t.typname
ORDER BY t.typname`,

	Domains: `
SELECT t.oid::bigint AS oid, t.typname AS name, format_type(t.typbasetype, t.typtypmod) AS base,
       t.typnotnull AS not_null, t.typdefault AS def,
       CASE WHEN t.typcollation <> 0 AND t.typcollation <> (SELECT b.typcollation FROM pg_type b WHERE b.oid = t.typbasetype) THEN
         (SELECT quote_ident(cn.nspname) || '.' || quote_ident(co.collname)
            FROM pg_collation co JOIN pg_namespace cn ON cn.oid = co.collnamespace WHERE co.oid = t.typcollation) END AS collation,
       coalesce((SELECT json_agg(json_build_object('name', c.conname, 'def', pg_get_constraintdef(c.oid)) ORDER BY c.conname)
                   FROM pg_constraint c WHERE c.contypid = t.oid AND c.contype = 'c'), '[]') AS checks
FROM pg_type t
JOIN pg_namespace n ON n.oid = t.typnamespace
WHERE n.nspname = $S AND t.typtype = 'd'
  AND NOT EXISTS (SELECT 1 FROM pg_depend xd WHERE xd.classid = 'pg_type'::regclass AND xd.objid = t.oid AND xd.deptype = 'e')
ORDER BY t.typname`,

	Composites: `
SELECT t.oid::bigint AS oid, t.typname AS name,
       json_agg(json_build_object('name', a.attname, 'type', format_type(a.atttypid, a.atttypmod),
         'collation', CASE WHEN a.attcollation <> 0 AND a.attcollation <> at.typcollation THEN
           (SELECT quote_ident(cn.nspname) || '.' || quote_ident(co.collname)
              FROM pg_collation co JOIN pg_namespace cn ON cn.oid = co.collnamespace WHERE co.oid = a.attcollation) END)
         ORDER BY a.attnum) AS attrs
FROM pg_type t
JOIN pg_namespace n ON n.oid = t.typnamespace
JOIN pg_class c ON c.oid = t.typrelid AND c.relkind = 'c'
JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
JOIN pg_type at ON at.oid = a.atttypid
WHERE n.nspname = $S AND t.typtype = 'c'
  AND NOT EXISTS (SELECT 1 FROM pg_depend xd WHERE xd.classid = 'pg_type'::regclass AND xd.objid = t.oid AND xd.deptype = 'e')
GROUP BY t.oid, t.typname
ORDER BY t.typname`,

	Ranges: `
SELECT t.oid::bigint AS oid, t.typname AS name, format_type(r.rngsubtype, NULL) AS subtype,
       (SELECT quote_ident(opn.nspname) || '.' || quote_ident(opc.opcname)
          FROM pg_opclass opc JOIN pg_namespace opn ON opn.oid = opc.opcnamespace
         WHERE opc.oid = r.rngsubopc AND NOT opc.opcdefault) AS opclass,
       CASE WHEN r.rngcollation <> 0 AND r.rngcollation <> (SELECT st.typcollation FROM pg_type st WHERE st.oid = r.rngsubtype) THEN
         (SELECT quote_ident(cn.nspname) || '.' || quote_ident(co.collname)
            FROM pg_collation co JOIN pg_namespace cn ON cn.oid = co.collnamespace WHERE co.oid = r.rngcollation) END AS collation,
       CASE WHEN r.rngsubdiff <> 0 THEN r.rngsubdiff::regproc::text END AS subdiff,
       CASE WHEN r.rngcanonical <> 0 THEN r.rngcanonical::regproc::text END AS canonical,
       (SELECT mt.typname FROM pg_type mt WHERE mt.oid = r.rngmultitypid) AS multirange
FROM pg_type t
JOIN pg_range r ON r.rngtypid = t.oid
JOIN pg_namespace n ON n.oid = t.typnamespace
WHERE n.nspname = $S
  AND NOT EXISTS (SELECT 1 FROM pg_depend xd WHERE xd.classid = 'pg_type'::regclass AND xd.objid = t.oid AND xd.deptype = 'e')
ORDER BY t.typname`,

	Functions: `
SELECT p.oid::bigint AS oid, p.proname AS name, p.prokind AS kind,
       pg_get_function_identity_arguments(p.oid) AS args,
       CASE WHEN p.prokind <> 'a' THEN pg_get_functiondef(p.oid) END AS def,
       p.prosqlbody IS NOT NULL AS sql_body
FROM pg_proc p
JOIN pg_namespace n ON n.oid = p.pronamespace
WHERE n.nspname = $S
  AND NOT EXISTS (SELECT 1 FROM pg_depend xd WHERE xd.classid = 'pg_proc'::regclass AND xd.objid = p.oid AND xd.deptype IN ('e', 'i'))
ORDER BY p.proname, p.oid`,

	// Sequences that are not identity sequences (those come with their column).
	Sequences: `
SELECT c.oid::bigint AS oid, c.relname AS name, format_type(s.seqtypid, NULL) AS type,
       s.seqstart AS start, s.seqincrement AS inc, s.seqmin AS min, s.seqmax AS max,
       s.seqcache AS cache, s.seqcycle AS cycle, c.relpersistence = 'u' AS unlogged,
       (SELECT json_build_object('table', tc.relname, 'column', a.attname)
          FROM pg_depend d
          JOIN pg_class tc ON tc.oid = d.refobjid
          JOIN pg_attribute a ON a.attrelid = d.refobjid AND a.attnum = d.refobjsubid
         WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid
           AND d.refclassid = 'pg_class'::regclass AND d.deptype = 'a') AS owned_by
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
JOIN pg_sequence s ON s.seqrelid = c.oid
WHERE n.nspname = $S AND c.relkind = 'S'
  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype IN ('i', 'e'))
ORDER BY c.relname`,

	// Current values of all sequences (incl. identity), copied to the target.
	SeqValues: `
SELECT sequencename AS name, last_value
FROM pg_sequences
WHERE schemaname = $S AND last_value IS NOT NULL
ORDER BY sequencename`,

	Tables: `
SELECT c.oid::bigint AS oid, c.relname AS name, c.relkind AS kind, c.relpersistence AS persistence,
       c.relispartition AS is_partition,
       CASE WHEN c.relkind = 'p' THEN pg_get_partkeydef(c.oid) END AS partkey,
       CASE WHEN c.relispartition THEN
         (SELECT pc.relname FROM pg_inherits i JOIN pg_class pc ON pc.oid = i.inhparent WHERE i.inhrelid = c.oid) END AS partition_of,
       CASE WHEN c.relispartition THEN pg_get_expr(c.relpartbound, c.oid) END AS bound,
       (SELECT array_agg(pc.relname ORDER BY i.inhseqno) FROM pg_inherits i JOIN pg_class pc ON pc.oid = i.inhparent
         WHERE i.inhrelid = c.oid AND NOT c.relispartition) AS inherits,
       c.reloptions AS options, c.relrowsecurity AS rls, c.relforcerowsecurity AS force_rls
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $S AND c.relkind IN ('r', 'p')
  AND NOT EXISTS (SELECT 1 FROM pg_depend xd WHERE xd.classid = 'pg_class'::regclass AND xd.objid = c.oid AND xd.deptype = 'e')
ORDER BY c.relispartition, c.relname`,

	Columns: `
SELECT c.relname AS table_name, a.attname AS name, format_type(a.atttypid, a.atttypmod) AS type,
       a.attnotnull AS not_null, a.attidentity AS identity, a.attgenerated AS generated,
       a.attislocal AS is_local, pg_get_expr(d.adbin, d.adrelid) AS def,
       CASE WHEN a.attcollation <> 0 AND a.attcollation <> t.typcollation THEN
         (SELECT quote_ident(cn.nspname) || '.' || quote_ident(co.collname)
            FROM pg_collation co JOIN pg_namespace cn ON cn.oid = co.collnamespace WHERE co.oid = a.attcollation) END AS collation,
       CASE WHEN a.attidentity <> '' THEN
         (SELECT json_build_object('name', sc.relname, 'start', s.seqstart, 'inc', s.seqincrement,
                                   'min', s.seqmin, 'max', s.seqmax, 'cache', s.seqcache, 'cycle', s.seqcycle)
            FROM pg_depend dd
            JOIN pg_sequence s ON s.seqrelid = dd.objid
            JOIN pg_class sc ON sc.oid = s.seqrelid
           WHERE dd.classid = 'pg_class'::regclass AND dd.refobjid = c.oid AND dd.refobjsubid = a.attnum
             AND dd.deptype = 'i') END AS identity_seq
FROM pg_attribute a
JOIN pg_class c ON c.oid = a.attrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
JOIN pg_type t ON t.oid = a.atttypid
LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
WHERE n.nspname = $S AND c.relkind IN ('r', 'p') AND a.attnum > 0 AND NOT a.attisdropped
ORDER BY c.relname, a.attnum`,

	// Named NOT NULL constraints exist from PostgreSQL 18 (contype 'n').
	NotNulls: `
SELECT c.relname AS table_name, con.conname AS name, a.attname AS column
FROM pg_constraint con
JOIN pg_class c ON c.oid = con.conrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = con.conkey[1]
WHERE n.nspname = $S AND con.contype = 'n' AND con.conislocal`,

	// Primary keys, unique, check, exclusion and foreign keys (no inherited copies).
	Constraints: `
SELECT con.oid::bigint AS oid, c.relname AS table_name, con.conname AS name, con.contype AS type,
       pg_get_constraintdef(con.oid) AS def,
       rn.nspname AS ref_schema, rc.relname AS ref_table
FROM pg_constraint con
JOIN pg_class c ON c.oid = con.conrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_class rc ON rc.oid = con.confrelid
LEFT JOIN pg_namespace rn ON rn.oid = rc.relnamespace
WHERE n.nspname = $S AND con.contype IN ('p', 'u', 'c', 'x', 'f')
  AND con.conparentid = 0 AND con.conislocal
ORDER BY c.relname, con.contype, con.conname`,

	// Indexes that do not belong to a constraint and are not partition copies.
	Indexes: `
SELECT ic.relname AS name, c.relname AS table_name, c.relkind AS table_kind, pg_get_indexdef(i.indexrelid) AS def
FROM pg_index i
JOIN pg_class ic ON ic.oid = i.indexrelid
JOIN pg_class c ON c.oid = i.indrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $S AND c.relkind IN ('r', 'p', 'm')
  AND NOT EXISTS (SELECT 1 FROM pg_constraint con WHERE con.conindid = i.indexrelid AND con.contype IN ('p', 'u', 'x'))
  AND NOT EXISTS (SELECT 1 FROM pg_inherits inh WHERE inh.inhrelid = i.indexrelid)
  AND NOT EXISTS (SELECT 1 FROM pg_depend xd WHERE xd.classid = 'pg_class'::regclass AND xd.objid = c.oid AND xd.deptype = 'e')
  AND ic.relname NOT LIKE 'nibptb\_%' -- temporary source indexes of pgTestBuilder (srcidx.go): never copied
ORDER BY c.relname, ic.relname`,

	Views: `
SELECT c.oid::bigint AS oid, c.relname AS name, c.relkind AS kind, pg_get_viewdef(c.oid, true) AS def, c.reloptions AS options
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $S AND c.relkind IN ('v', 'm')
  AND NOT EXISTS (SELECT 1 FROM pg_depend xd WHERE xd.classid = 'pg_class'::regclass AND xd.objid = c.oid AND xd.deptype = 'e')
ORDER BY c.relname`,

	// Which views use which other relations (to order views).
	ViewDeps: `
SELECT DISTINCT v.relname AS view, d.refobjid::regclass::text AS uses
FROM pg_rewrite r
JOIN pg_class v ON v.oid = r.ev_class
JOIN pg_namespace n ON n.oid = v.relnamespace
JOIN pg_depend d ON d.classid = 'pg_rewrite'::regclass AND d.objid = r.oid AND d.refclassid = 'pg_class'::regclass
WHERE n.nspname = $S AND v.relkind IN ('v', 'm') AND d.refobjid <> v.oid`,

	Triggers: `
SELECT t.tgname AS name, c.relname AS table_name, pg_get_triggerdef(t.oid) AS def, t.tgenabled AS enabled
FROM pg_trigger t
JOIN pg_class c ON c.oid = t.tgrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $S AND NOT t.tgisinternal AND t.tgparentid = 0
ORDER BY c.relname, t.tgname`,

	Rules: `
SELECT r.rulename AS name, c.relname AS table_name, pg_get_ruledef(r.oid, true) AS def
FROM pg_rewrite r
JOIN pg_class c ON c.oid = r.ev_class
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $S AND r.rulename <> '_RETURN'
ORDER BY c.relname, r.rulename`,

	Policies: `
SELECT pol.polname AS name, c.relname AS table_name, pol.polpermissive AS permissive, pol.polcmd AS cmd,
       (SELECT array_agg(CASE WHEN r = 0 THEN 'PUBLIC' ELSE quote_ident(pg_get_userbyid(r)) END) FROM unnest(pol.polroles) r) AS roles,
       pg_get_expr(pol.polqual, pol.polrelid) AS qual,
       pg_get_expr(pol.polwithcheck, pol.polrelid) AS with_check
FROM pg_policy pol
JOIN pg_class c ON c.oid = pol.polrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $S
ORDER BY c.relname, pol.polname`,

	Statistics: `
SELECT s.stxname AS name, c.relname AS table_name, pg_get_statisticsobjdef(s.oid) AS def
FROM pg_statistic_ext s
JOIN pg_class c ON c.oid = s.stxrelid
JOIN pg_namespace n ON n.oid = s.stxnamespace
WHERE n.nspname = $S
ORDER BY s.stxname`,

	// Comments on everything in the schema; "target" is the SQL object reference
	// without the schema (it is added when generating).
	Comments: `
SELECT * FROM (
  SELECT CASE c.relkind WHEN 'v' THEN 'VIEW' WHEN 'm' THEN 'MATERIALIZED VIEW' WHEN 'S' THEN 'SEQUENCE'
                        WHEN 'i' THEN 'INDEX' WHEN 'I' THEN 'INDEX' WHEN 'f' THEN 'FOREIGN TABLE'
                        WHEN 'c' THEN 'TYPE' ELSE 'TABLE' END AS kind,
         c.relname AS rel, NULL::text AS sub, NULL::text AS args, d.description AS comment
  FROM pg_description d JOIN pg_class c ON c.oid = d.objoid AND d.classoid = 'pg_class'::regclass AND d.objsubid = 0
  JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = $S
  UNION ALL
  SELECT 'COLUMN', c.relname, a.attname, NULL, d.description
  FROM pg_description d JOIN pg_class c ON c.oid = d.objoid AND d.classoid = 'pg_class'::regclass AND d.objsubid > 0
  JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = d.objsubid
  JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = $S
  UNION ALL
  SELECT CASE WHEN con.contypid <> 0 THEN 'DOMAIN CONSTRAINT' ELSE 'CONSTRAINT' END,
         coalesce(c.relname, t.typname), con.conname, NULL, d.description
  FROM pg_description d JOIN pg_constraint con ON con.oid = d.objoid AND d.classoid = 'pg_constraint'::regclass
  LEFT JOIN pg_class c ON c.oid = con.conrelid LEFT JOIN pg_type t ON t.oid = con.contypid
  JOIN pg_namespace n ON n.oid = con.connamespace WHERE n.nspname = $S
  UNION ALL
  SELECT CASE p.prokind WHEN 'p' THEN 'PROCEDURE' WHEN 'a' THEN 'AGGREGATE' ELSE 'FUNCTION' END,
         p.proname, NULL, pg_get_function_identity_arguments(p.oid), d.description
  FROM pg_description d JOIN pg_proc p ON p.oid = d.objoid AND d.classoid = 'pg_proc'::regclass
  JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = $S
  UNION ALL
  SELECT CASE t.typtype WHEN 'd' THEN 'DOMAIN' ELSE 'TYPE' END, t.typname, NULL, NULL, d.description
  FROM pg_description d JOIN pg_type t ON t.oid = d.objoid AND d.classoid = 'pg_type'::regclass
  JOIN pg_namespace n ON n.oid = t.typnamespace WHERE n.nspname = $S AND t.typtype <> 'c'
  UNION ALL
  SELECT 'TRIGGER', c.relname, tg.tgname, NULL, d.description
  FROM pg_description d JOIN pg_trigger tg ON tg.oid = d.objoid AND d.classoid = 'pg_trigger'::regclass
  JOIN pg_class c ON c.oid = tg.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = $S
  UNION ALL
  SELECT 'RULE', c.relname, r.rulename, NULL, d.description
  FROM pg_description d JOIN pg_rewrite r ON r.oid = d.objoid AND d.classoid = 'pg_rewrite'::regclass
  JOIN pg_class c ON c.oid = r.ev_class JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = $S
  UNION ALL
  SELECT 'POLICY', c.relname, pol.polname, NULL, d.description
  FROM pg_description d JOIN pg_policy pol ON pol.oid = d.objoid AND d.classoid = 'pg_policy'::regclass
  JOIN pg_class c ON c.oid = pol.polrelid JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = $S
  UNION ALL
  SELECT 'STATISTICS', s.stxname, NULL, NULL, d.description
  FROM pg_description d JOIN pg_statistic_ext s ON s.oid = d.objoid AND d.classoid = 'pg_statistic_ext'::regclass
  JOIN pg_namespace n ON n.oid = s.stxnamespace WHERE n.nspname = $S
) x ORDER BY kind, rel, sub`,

	// Privileges (without the owner's own). kind: TABLE, SEQUENCE, COLUMN, ROUTINE, TYPE, SCHEMA.
	Grants: `
WITH g AS (
  SELECT CASE WHEN c.relkind = 'S' THEN 'SEQUENCE' ELSE 'TABLE' END AS kind, c.relname AS obj, NULL::text AS sub,
         NULL::text AS args, a.grantee, a.privilege_type AS priv, a.is_grantable AS grantable, a.grantee = c.relowner AS is_owner
  FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace, aclexplode(c.relacl) a
  WHERE n.nspname = $S AND c.relkind IN ('r', 'p', 'v', 'm', 'S')
  UNION ALL
  SELECT 'COLUMN', c.relname, at.attname, NULL, a.grantee, a.privilege_type, a.is_grantable, a.grantee = c.relowner
  FROM pg_attribute at JOIN pg_class c ON c.oid = at.attrelid JOIN pg_namespace n ON n.oid = c.relnamespace,
       aclexplode(at.attacl) a
  WHERE n.nspname = $S AND at.attacl IS NOT NULL
  UNION ALL
  SELECT 'ROUTINE', p.proname, NULL, pg_get_function_identity_arguments(p.oid), a.grantee, a.privilege_type, a.is_grantable, a.grantee = p.proowner
  FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace, aclexplode(p.proacl) a
  WHERE n.nspname = $S AND p.prokind <> 'a'
  UNION ALL
  SELECT 'TYPE', t.typname, NULL, NULL, a.grantee, a.privilege_type, a.is_grantable, a.grantee = t.typowner
  FROM pg_type t JOIN pg_namespace n ON n.oid = t.typnamespace, aclexplode(t.typacl) a
  WHERE n.nspname = $S
  UNION ALL
  SELECT 'SCHEMA', n.nspname, NULL, NULL, a.grantee, a.privilege_type, a.is_grantable, a.grantee = n.nspowner
  FROM pg_namespace n, aclexplode(n.nspacl) a
  WHERE n.nspname = $S
)` + grantRoleNames,

	// Objects pgTestBuilder does not copy (reported as warnings).
	Unsupported: `
SELECT kind, count(*) AS n FROM (
  SELECT 'aggregate' AS kind FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = $S AND p.prokind = 'a'
  UNION ALL SELECT 'operator' FROM pg_operator o JOIN pg_namespace n ON n.oid = o.oprnamespace WHERE n.nspname = $S
  UNION ALL SELECT 'operator class' FROM pg_opclass o JOIN pg_namespace n ON n.oid = o.opcnamespace WHERE n.nspname = $S
  UNION ALL SELECT 'operator family' FROM pg_opfamily o JOIN pg_namespace n ON n.oid = o.opfnamespace WHERE n.nspname = $S
  UNION ALL SELECT 'collation' FROM pg_collation o JOIN pg_namespace n ON n.oid = o.collnamespace WHERE n.nspname = $S
  UNION ALL SELECT 'conversion' FROM pg_conversion o JOIN pg_namespace n ON n.oid = o.connamespace WHERE n.nspname = $S
  UNION ALL SELECT 'text search configuration' FROM pg_ts_config o JOIN pg_namespace n ON n.oid = o.cfgnamespace WHERE n.nspname = $S
  UNION ALL SELECT 'text search dictionary' FROM pg_ts_dict o JOIN pg_namespace n ON n.oid = o.dictnamespace WHERE n.nspname = $S
  UNION ALL SELECT 'foreign table' FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = $S AND c.relkind = 'f'
  UNION ALL SELECT 'base type' FROM pg_type t JOIN pg_namespace n ON n.oid = t.typnamespace
    WHERE n.nspname = $S AND t.typtype = 'b' AND t.typcategory <> 'A'
) u GROUP BY kind ORDER BY kind`,

	// Objects that depend on ignored tables (directly or through other objects).
	IgnoredDeps: `
WITH RECURSIVE dep(classid, objid) AS (
    SELECT 'pg_class'::regclass::oid, c.oid FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
     WHERE n.nspname = $S AND c.relname = ANY ($IGNORED)
  UNION
    SELECT 'pg_type'::regclass::oid, c.reltype FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
     WHERE n.nspname = $S AND c.relname = ANY ($IGNORED)
  UNION
    SELECT CASE WHEN d.classid = 'pg_rewrite'::regclass THEN 'pg_class'::regclass::oid ELSE d.classid END,
           CASE WHEN d.classid = 'pg_rewrite'::regclass THEN r.ev_class ELSE d.objid END
    FROM dep
    JOIN pg_depend d ON d.refclassid = dep.classid AND d.refobjid = dep.objid AND d.deptype = 'n'
    LEFT JOIN pg_rewrite r ON d.classid = 'pg_rewrite'::regclass AND r.oid = d.objid
)
SELECT DISTINCT classid::regclass::text AS catalog, objid::bigint AS oid FROM dep`,
}

// grantRoleNames finishes the Grants query: role names instead of oids.
const grantRoleNames = `
SELECT kind, obj, sub, args,
       CASE WHEN grantee = 0 THEN 'PUBLIC' ELSE quote_ident(pg_get_userbyid(grantee)) END AS grantee,
       CASE WHEN grantee = 0 THEN true ELSE EXISTS (SELECT 1 FROM pg_roles WHERE oid = grantee) END AS known,
       priv, grantable, is_owner
FROM g`
