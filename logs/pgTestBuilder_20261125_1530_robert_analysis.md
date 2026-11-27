<!-- pdf-style: text=1E2A3A heading=1E2A3A accent=E8A020 section=1E2A3A section-text=FFFFFF table-head=1E2A3A table-head-text=FFFFFF stripe=EEF1F4 lines=D4DAE2 quote-fill=EEF1F4 muted=6B7A8D -->

# Log analysis: pgTestBuilder_20261125_1530_robert.log

pgTestBuilder 1.4.0 (dev build), 2026-11-25 16:04

## Overview

```text
File:      /Volumes/ClaudeData/pgTestBuilder/logs/pgTestBuilder_20261125_1530_robert.log (447.7 kB, 1,420 events)
Log:       pgTestBuilder 1.4.0 (dev build) detailed log, started 2026-11-25 15:30:32 CET
Session:   15:30:32.907 - 16:04:31.678 (33m58.771s)
Errors:    0    Warnings (Log lines): 0

Start information
  pgTestBuilder 1.4.0 (dev build) on darwin/arm64 (go1.27.1), OS user robert
  data folder: /Volumes/ClaudeData/pgTestBuilder (the folder the program was started from, which has profiles/)
  profile: /Volumes/ClaudeData/pgTestBuilder/profiles/192.168.178.140_5432_nibble_nibsec_10m.json
  masking policy: /Volumes/ClaudeData/pgTestBuilder/policies/default.json (fingerprint 6bf6d230a861)
  locales: NL file 775ed9341db0, DE file a58d8d789906, UK file 98c9547cafe8, ES file d1f441a1a9e8
  source: postgres@192.168.178.140:5432/nibble, schema nibsec_10m, PostgreSQL 18.6, 42 tables, 86 foreign keys

Temporary source indexes
  15:31:16.937  nibptb_sales_orders_contact_id_customer…    25.918s  created on sales_orders (contact_id, customer_id), 29,999,616 rows
  15:31:21.380  nibptb_purchase_order_lines_po_id_suppl…     4.443s  created on purchase_order_lines (po_id, supplier_id), 9,999,884 rows
  15:31:24.860  nibptb_tickets_contact_id_customer_id        3.479s  created on tickets (contact_id, customer_id), 5,000,167 rows

Runs
  Run            Outcome    Start                  Time   Steps  Errors
  detect#1       done       15:30:38.735         2.023s      42       0
  calculate#1    done       15:31:24.861      33m6.749s     410       0
```

## Where the time went: detect#1

```text
detect#1, done, 2.023s

Slowest 20 steps
       116.9ms      6%  detect product_categories (30 rows)
       116.0ms      6%  detect stock_levels (1,000 rows)
       113.6ms      6%  detect departments (14 rows)
        70.7ms      3%  detect price_lists (4 rows)
        55.9ms      3%  detect addresses (1,000 rows)
        49.2ms      2%  detect attachments (1,000 rows)
        46.9ms      2%  detect customer_contacts (1,000 rows)
        44.8ms      2%  detect suppliers (1,000 rows)
        42.7ms      2%  detect shipment_lines (1,000 rows)
        41.8ms      2%  detect shipments (1,000 rows)
        41.5ms      2%  detect products (1,000 rows)
        40.5ms      2%  detect ticket_comments (1,000 rows)
        39.2ms      2%  detect employees (1,000 rows)
        39.1ms      2%  detect invoices (1,000 rows)
        38.4ms      2%  detect tickets (1,000 rows)
        38.3ms      2%  detect sales_orders (1,000 rows)
        37.1ms      2%  detect bill_of_materials (1,000 rows)
        36.9ms      2%  detect invoice_lines (1,000 rows)
        36.5ms      2%  detect timesheets (1,000 rows)
        36.3ms      2%  detect customers (1,000 rows)

Per kind           Steps        Total  Share      Average          Max
detect                42       1.803s    89%       42.9ms      116.9ms

```

## Where the time went: calculate#1

```text
calculate#1, done, 33m6.749s

Phase                                  Time  Share
selection: driving + full           13.878s     1%
selection: down                  14m39.614s    44%
selection: orphans                  26.043s     1%
selection: up                     17m9.283s    52%
selection: counts                   36.561s     2%

Slowest 20 steps
     1m28.075s      4%  select Up, round 1: shipment_lines → sales_order_lines (7,646,063 rows)
         1m19s      4%  select Down, round 3: sales_order_lines → shipment_lines (12,146,655 rows)
     1m18.624s      4%  select Down, round 3: stock_levels → sales_order_lines (12,303,003 rows)
     1m10.822s      4%  select Down, round 4: sales_order_lines → shipment_lines (7,691,681 rows)
      1m5.073s      3%  select Down, round 3: shipments → shipment_lines (9,220,833 rows)
      1m3.822s      3%  select Down, round 2: sales_orders → sales_order_lines (16,202,133 rows)
        58.04s      3%  select Down, round 4: sales_order_lines → invoice_lines (8,260,638 rows)
       53.738s      3%  select Down, round 3: sales_order_lines → invoice_lines
       50.282s      3%  select Up, round 1: invoices → sales_orders (7,351,600 rows)
       46.511s      2%  select Up, round 1: shipment_lines → shipments (6,481,412 rows)
       44.311s      2%  select Down, round 3: invoices → invoice_lines (5,637,012 rows)
       43.255s      2%  select Up, round 1: sales_order_lines → stock_levels (6,728,593 rows)
       41.521s      2%  select Up, round 1: invoice_lines → invoices (7,083,835 rows)
         39.9s      2%  select Up, round 1: invoices → addresses (7,768,271 rows)
       39.691s      2%  select Up, round 2: customer_contacts → persons (1,579,232 rows)
       38.867s      2%  select Up, round 1: sales_orders → addresses (5,675,018 rows)
       38.017s      2%  select Up, round 1: invoice_lines → sales_order_lines (230,203 rows)
       35.654s      2%  select Up, round 1: sales_order_lines → sales_orders (3,231,222 rows)
       32.356s      2%  select Up, round 1: shipments → sales_orders (1,742,982 rows)
       28.298s      1%  select Down, round 2: invoices → invoice_lines (6,673,311 rows)

Per kind           Steps        Total  Share      Average          Max
select               410   32m54.468s    99%       4.816s    1m28.075s

```

### Tables (top 40 by total time)

```text
Table                             Selection       Copy        Rows     Rows/s      Keys    Analyze        Total
sales_order_lines                  4m35.13s          -           -          -         -          -     4m35.13s
addresses                          4m3.598s          -           -          -         -          -     4m3.598s
shipment_lines                    3m42.091s          -           -          -         -          -    3m42.091s
sales_orders                      3m35.341s          -           -          -         -          -    3m35.341s
invoice_lines                     3m22.508s          -           -          -         -          -    3m22.508s
invoices                           2m7.343s          -           -          -         -          -     2m7.343s
persons                           1m35.485s          -           -          -         -          -    1m35.485s
shipments                         1m23.669s          -           -          -         -          -    1m23.669s
stock_levels                      1m14.555s          -           -          -         -          -    1m14.555s
customers                          1m1.182s          -           -          -         -          -     1m1.182s
products                            56.218s          -           -          -         -          -      56.218s
customer_contacts                   52.763s          -           -          -         -          -      52.763s
employees                           45.934s          -           -          -         -          -      45.934s
ticket_comments                     40.576s          -           -          -         -          -      40.576s
payments                            35.888s          -           -          -         -          -      35.888s
tickets                             25.541s          -           -          -         -          -      25.541s
timesheets                          18.305s          -           -          -         -          -      18.305s
purchase_order_lines                12.096s          -           -          -         -          -      12.096s
product_suppliers                   10.255s          -           -          -         -          -      10.255s
purchase_orders                      6.336s          -           -          -         -          -       6.336s
project_members                      6.258s          -           -          -         -          -       6.258s
customer_notes                        6.19s          -           -          -         -          -        6.19s
warehouses                           5.991s          -           -          -         -          -       5.991s
attachments                          5.684s          -           -          -         -          -       5.684s
login_events                         5.089s          -           -          -         -          -       5.089s
projects                              4.38s          -           -          -         -          -        4.38s
payment_cards                        3.192s          -           -          -         -          -       3.192s
suppliers                            2.945s          -           -          -         -          -       2.945s
employee_notes                       1.403s          -           -          -         -          -       1.403s
vehicles                             1.144s          -           -          -         -          -       1.144s
departments                         637.5ms          -           -          -         -          -      637.5ms
units_of_measure                    334.4ms          -           -          -         -          -      334.4ms
regions                             113.5ms          -           -          -         -          -      113.5ms
bill_of_materials                   102.0ms          -           -          -         -          -      102.0ms
app_settings                         35.8ms          -           -          -         -          -       35.8ms
exchange_rates                       32.7ms          -           -          -         -          -       32.7ms
customer_segments                    31.0ms          -           -          -         -          -       31.0ms
product_categories                   27.9ms          -           -          -         -          -       27.9ms
countries                            26.7ms          -           -          -         -          -       26.7ms
currencies                           23.4ms          -           -          -         -          -       23.4ms
...
```

## SQL statements

```text
Statement                             Count        Total  Share      Average          Max
INSERT                                  294   31m42.386s    94%       6.471s    1m28.075s
SELECT                                   89      38.068s     2%      427.7ms        6.34s
CREATE INDEX                             45      34.447s     2%      765.5ms      25.918s
ANALYZE                                  70      23.641s     1%      337.7ms       2.619s
DELETE                                    2      11.522s     1%       5.761s      10.596s
EXPLAIN                                 267      10.848s     1%       40.6ms      239.4ms
CREATE TABLE                             42      403.8ms     0%        9.6ms       13.3ms
DROP TABLE                               42      270.9ms     0%        6.5ms       10.4ms
ROLLBACK                                  2       23.8ms     0%       11.9ms       16.0ms
SET                                       3       23.3ms     0%        7.8ms        9.3ms
BEGIN                                     2       14.2ms     0%        7.1ms        8.0ms

All statements on source and target, all runs: 33m41.648s in total (time in the database plus the round trip).
```

## Errors

```text
No errors.
```

