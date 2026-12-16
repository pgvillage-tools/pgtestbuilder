# Performance

Measured in a small sandbox (2 CPU cores, 7 GB RAM, PostgreSQL 16) with pgdemo's Nibble schema,
10 % of the customers as driving table:

| Nibble size | Source rows | Selected rows | Selection | Copy | Keys/indexes/FKs | Total build |
|-------------|-------------|---------------|-----------|------|------------------|-------------|
| 100,000     | 4.7 M       | 610,539       | ~8 s      | 2.3 s | 1.2 s           | ~15 s       |
| 300,000     | 14.1 M      | 1,820,623     | ~29 s     | 5.2 s | 3.9 s           | ~40 s       |

Time grows in line with the data; no statement degrades at the larger size. In both runs every
table in the target held exactly the selected rows and all 81 foreign keys were accepted.

## Real server: PostgreSQL 18.6, Nibble at 10,000,000

471 M source rows, 10 % of the customers as driving table (seed 48715223), 61,423,164 rows
selected and copied into a schema in the same database. pgTestBuilder ran on a Mac.

| Run | Version / connection          | Selection  | Copy      | Keys/indexes/FKs | Total build |
|-----|-------------------------------|------------|-----------|------------------|-------------|
| 1   | Calculate only, first version | 1 h 05 m 50 s | –      | –                | –           |
| 2   | more memory, no UPDATE        | 29 m 41 s  | 5 m 16 s  | 4 m 12 s         | 39 m 38 s   |
| 3   | carried FK columns, other network route | 18 m 58 s | 7 m 18 s | 4 m 05 s | 30 m 29 s |
| 4   | same, wired 1 Gbit/s Ethernet | 18 m 52 s  | 4 m 34 s  | 4 m 04 s         | 27 m 25 s   |

Every run selected exactly the same 61,423,164 rows. Notes:

- The selection runs entirely on the server (only SQL text crosses the network), so its time
  does not depend on the connection. In run 4 it was: down 9 m 47 s, up 8 m 30 s, the rest
  under 30 s.
- The copy is the only part where the data passes through the machine running pgTestBuilder.
  Over 1 Gbit/s Ethernet it used about a quarter of the link (~22–25 MB/s each way): the limit
  is reading and writing on the server, not the network. On a slower route (run 3) it took
  2½ minutes longer.
- Keys, indexes and foreign key checks run on the server: ~4 minutes in every run.
- Query plans (logged for slow steps) showed two causes, fixed without any change on the source:
  - down steps used `SELECT DISTINCT` over all carried columns: a big sort or hash aggregate
    (spilling to disk) for duplicates that cannot occur. Removed: `ON CONFLICT DO NOTHING`
    already skips rows that are selected (also duplicates within one statement);
  - key tables were analyzed only at the end of a round, so steps later in the same round
    planned with "200 rows" for tables of millions (index loops instead of hash joins). A key
    table is now analyzed right after the step in which it doubled;
  - up steps first subtract the keys that are already selected (`EXCEPT`) and only look up the
    remaining ones in the parent table (an up step that finds nothing no longer scans it).
  At Nibble secure 1,000,000 (52 M rows, sandbox): selection 2 m 4 s → 1 m 35 s, the selected
  rows identical (6,770,653 rows compared, 0 differences).
- Still open: down steps that find 0 rows (children already reached another way) still join
  the whole child table before ON CONFLICT skips everything.

- The selection only checks a relationship when the table it starts from got new rows in the
  previous round (349 instead of 937 statements at 100,000).
- The key tables are analyzed after the driving rows and after the down phase, so PostgreSQL
  plans the joins with their real size (temporary tables are never analyzed automatically).
- The selection session gets more memory (this session only, no special rights needed):
  `temp_buffers = 1GB` for the temporary key tables and `work_mem = 256MB` for joins and
  DISTINCT. The build transaction on the target gets `maintenance_work_mem = 1GB` (index builds)
  and `work_mem = 256MB` (key and foreign key checks).
- The up phase no longer rewrites every selected key first (no UPDATE): the first round simply
  takes all selected rows.
- The key tables also hold the foreign key columns that the up phase needs, filled when a row
  is selected. Finding the parents then needs no second pass over the (large) child table; the
  parent table is joined by its key. (Measured: up phase 25 % faster at 14 M source rows.)
- An enforced foreign key to a unique key that contains the primary key, such as
  `(contact_id, customer_id) → (id, customer_id)`, is matched on the primary key alone.
- A key table gets new statistics (ANALYZE) whenever it has at least doubled during the
  selection.
- The Log shows every selection statement and table copy that takes 5 seconds or more, and the
  time per phase of the selection and the build:
  `Selection phases: driving + full … · down … · orphans … · up … · counts …`
  `Build phases: structure … · data copy … · keys, indexes, views … · … · analyze … · owners …`
