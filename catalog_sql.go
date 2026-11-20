package main

import "strings"

// Catalog queries. $1 is always the schema name.
// Partitions are skipped (they are handled through their partitioned parent).

const sqlTables = `
SELECT c.relname::text            AS name,
       c.reltuples::bigint        AS rows,
       c.relkind = 'p'            AS partitioned
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1
  AND c.relkind IN ('r', 'p')
  AND NOT c.relispartition
ORDER BY c.relname`

const sqlColumns = `
SELECT c.relname::text                          AS table_name,
       a.attname::text                          AS name,
       format_type(a.atttypid, a.atttypmod)     AS type,
       a.attnotnull                             AS not_null,
       a.attgenerated::text                     AS generated
FROM pg_attribute a
JOIN pg_class c     ON c.oid = a.attrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1
  AND c.relkind IN ('r', 'p')
  AND NOT c.relispartition
  AND a.attnum > 0
  AND NOT a.attisdropped
ORDER BY c.relname, a.attnum`

const sqlPrimaryKeys = `
SELECT c.relname::text AS table_name,
       array_agg(a.attname::text ORDER BY k.ord) AS columns
FROM pg_constraint con
JOIN pg_class c     ON c.oid = con.conrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
CROSS JOIN LATERAL unnest(con.conkey) WITH ORDINALITY AS k(attnum, ord)
JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = k.attnum
WHERE n.nspname = $1
  AND con.contype = 'p'
  AND con.conparentid = 0
GROUP BY c.relname`

// conenforced and conperiod exist from PostgreSQL 18: see foreignKeysSQL.
const sqlForeignKeys = `
SELECT con.conname::text AS name,
       cc.relname::text  AS child,
       (SELECT array_agg(a.attname::text ORDER BY k.ord)
          FROM unnest(con.conkey) WITH ORDINALITY AS k(attnum, ord)
          JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = k.attnum) AS child_cols,
       pn.nspname::text  AS parent_schema,
       pc.relname::text  AS parent,
       (SELECT array_agg(a.attname::text ORDER BY k.ord)
          FROM unnest(con.confkey) WITH ORDINALITY AS k(attnum, ord)
          JOIN pg_attribute a ON a.attrelid = con.confrelid AND a.attnum = k.attnum) AS parent_cols,
       (SELECT bool_and(a.attnotnull)
          FROM pg_attribute a
         WHERE a.attrelid = con.conrelid AND a.attnum = ANY (con.conkey)) AS required,
       CASE con.confdeltype WHEN 'a' THEN 'NO ACTION' WHEN 'r' THEN 'RESTRICT' WHEN 'c' THEN 'CASCADE'
                            WHEN 'n' THEN 'SET NULL'  WHEN 'd' THEN 'SET DEFAULT' END AS on_delete,
       con.condeferrable AS deferrable,
       con.conenforced   AS enforced,
       con.conperiod     AS temporal
FROM pg_constraint con
JOIN pg_class cc     ON cc.oid = con.conrelid
JOIN pg_namespace cn ON cn.oid = cc.relnamespace
JOIN pg_class pc     ON pc.oid = con.confrelid
JOIN pg_namespace pn ON pn.oid = pc.relnamespace
WHERE cn.nspname = $1
  AND con.contype = 'f'
  AND con.conparentid = 0
ORDER BY cc.relname, con.conname`

// Unique keys: primary keys, unique constraints and unique indexes
// (without partial and expression indexes; INCLUDE columns are not part of the key).
const sqlUniqueKeys = `
SELECT c.relname::text AS table_name,
       array_agg(a.attname::text ORDER BY k.ord) AS columns
FROM pg_index i
JOIN pg_class c     ON c.oid = i.indrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
CROSS JOIN LATERAL unnest(i.indkey::int2[]) WITH ORDINALITY AS k(attnum, ord)
JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = k.attnum
WHERE n.nspname = $1
  AND c.relkind IN ('r', 'p')
  AND NOT c.relispartition
  AND i.indisunique
  AND i.indpred IS NULL
  AND NOT (0 = ANY (i.indkey::int2[]))
  AND k.ord <= i.indnkeyatts
GROUP BY c.relname, i.indexrelid
ORDER BY 1`

// foreignKeysSQL is sqlForeignKeys for a server version: NOT ENFORCED and
// temporal (PERIOD) foreign keys exist from PostgreSQL 18 (temporal keys were
// in the development of 17 but left out of its release), so on older servers
// every foreign key is enforced and none is temporal.
func foreignKeysSQL(version int) string {
	q := sqlForeignKeys
	if version < 180000 {
		q = strings.Replace(q, "con.conenforced   AS enforced", "true              AS enforced", 1)
		q = strings.Replace(q, "con.conperiod     AS temporal", "false             AS temporal", 1)
	}
	return q
}
