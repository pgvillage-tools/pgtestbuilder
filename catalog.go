package main

import (
	"sort"
	"strconv"
	"strings"
)

// The catalog is our in-memory picture of the source schema(s). It has no
// database code, so it can be tested on its own.
//
// With one schema, tables are known by their own name ("customers"). With
// several schemas (MergeCatalogs), every table is known as "schema.table" and
// FKs between the selected schemas link those names; the FK names are
// qualified the same way, so equal constraint names in two schemas stay apart.

type Column struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	NotNull   bool   `json:"not_null"`
	Generated string `json:"generated"` // "", "s" (stored) or "v" (virtual, PG 18)
}

// FK is a real foreign key read from pg_constraint.
type FK struct {
	Name         string   `json:"name"`
	Child        string   `json:"child"`
	ChildCols    []string `json:"child_cols"`
	ParentSchema string   `json:"parent_schema"`
	Parent       string   `json:"parent"`
	ParentCols   []string `json:"parent_cols"`
	Required     bool     `json:"required"` // all child columns NOT NULL
	OnDelete     string   `json:"on_delete"`
	Deferrable   bool     `json:"deferrable"`
	Enforced     bool     `json:"enforced"` // false = NOT ENFORCED (PG 18)
	Temporal     bool     `json:"temporal"` // PERIOD foreign key (PG 18)
}

type Table struct {
	Name        string // key in Catalog.Tables: "table", or "schema.table" with several schemas
	Schema      string // source schema
	Rel         string // table name in its schema
	Rows        int64  // estimate (pg_class.reltuples) or exact count
	RowsKnown   bool
	Partitioned bool
	Columns     []Column
	PK          []string
	UniqueKeys  [][]string // primary key and unique constraints/indexes (no partial or expression indexes)
	Out         []*FK      // FKs of this table (to parents in the selected schemas)
	In          []*FK      // FKs of other tables pointing to this one (incl. self references)
	External    []*FK      // FKs to tables in schemas that are not selected (ignored)
}

type Catalog struct {
	Schema  string   // the source schema (the first one when there are several)
	Schemas []string // all source schemas, sorted; empty means just Schema
	Tables  map[string]*Table
	Names   []string // sorted
	FKs     []*FK
}

// SchemaList returns the source schemas.
func (c *Catalog) SchemaList() []string {
	if len(c.Schemas) == 0 {
		return []string{c.Schema}
	}
	return c.Schemas
}

// Multi reports whether the catalog spans several schemas.
func (c *Catalog) Multi() bool { return len(c.Schemas) > 1 }

// HasSchema reports whether s is one of the source schemas.
func (c *Catalog) HasSchema(s string) bool { return contains(c.SchemaList(), s) }

// Key is the name of table rel of schema in this catalog.
func (c *Catalog) Key(schema, rel string) string {
	if !c.Multi() {
		return rel
	}
	return schema + "." + rel
}

// Internal reports whether an FK points to a table of the catalog (so it is
// followed and recreated in the target).
func (c *Catalog) Internal(f *FK) bool {
	return c.HasSchema(f.ParentSchema) && c.Tables[f.Parent] != nil
}

// Q is the quoted, schema-qualified source name of a table.
func (c *Catalog) Q(name string) string {
	if t := c.Tables[name]; t != nil && t.Rel != "" {
		return quoteIdent(t.Schema) + "." + quoteIdent(t.Rel)
	}
	return quoteIdent(c.Schema) + "." + quoteIdent(name)
}

// SchemaOf returns the source schema and the plain table name of a table.
func (c *Catalog) SchemaOf(name string) (schema, rel string) {
	if t := c.Tables[name]; t != nil && t.Rel != "" {
		return t.Schema, t.Rel
	}
	return c.Schema, name
}

// FindRel finds a table by its plain name, preferring the given schema; with
// several matches in other schemas it returns nil (ambiguous).
func (c *Catalog) FindRel(rel, prefer string) *Table {
	if !c.Multi() {
		return c.Tables[rel]
	}
	if t := c.Tables[prefer+"."+rel]; t != nil {
		return t
	}
	var found *Table
	for _, s := range c.Schemas {
		if t := c.Tables[s+"."+rel]; t != nil {
			if found != nil {
				return nil
			}
			found = t
		}
	}
	return found
}

// splitID splits a column id "table.column" (the table may be "schema.table").
func splitID(id string) (table, column string) {
	i := strings.LastIndexByte(id, '.')
	if i < 0 {
		return id, ""
	}
	return id[:i], id[i+1:]
}

// MergeCatalogs joins the catalogs of several schemas into one: tables become
// "schema.table", FKs between them are internal, FKs to other schemas stay
// external. One catalog is returned as it is.
func MergeCatalogs(cats []*Catalog) *Catalog {
	if len(cats) == 1 {
		return cats[0]
	}
	m := &Catalog{Tables: map[string]*Table{}}
	for _, c := range cats {
		m.Schemas = append(m.Schemas, c.Schema)
	}
	sort.Strings(m.Schemas)
	m.Schema = m.Schemas[0]
	for _, c := range cats {
		for _, t := range c.Tables {
			t.Name = m.Key(c.Schema, t.Rel)
			m.Tables[t.Name] = t
		}
		for _, f := range c.FKs {
			f.Child = m.Key(c.Schema, f.Child)
			if m.HasSchema(f.ParentSchema) {
				f.Parent = m.Key(f.ParentSchema, f.Parent)
			}
			f.Name = c.Schema + "." + f.Name
			m.FKs = append(m.FKs, f)
		}
	}
	m.link()
	return m
}

// link sorts the table names and attaches every FK to its tables.
func (c *Catalog) link() {
	c.Names = c.Names[:0]
	for n, t := range c.Tables {
		c.Names = append(c.Names, n)
		t.Out, t.In, t.External = nil, nil, nil
	}
	sort.Strings(c.Names)
	for _, fk := range c.FKs {
		child := c.Tables[fk.Child]
		if child == nil {
			continue // FK on a table we do not handle (e.g. a partition)
		}
		parent := c.Tables[fk.Parent]
		if !c.Internal(fk) {
			child.External = append(child.External, fk)
			continue
		}
		child.Out = append(child.Out, fk)
		parent.In = append(parent.In, fk)
	}
}

func (f *FK) Self() bool { return f.Child == f.Parent }

func (t *Table) Column(name string) *Column {
	for i := range t.Columns {
		if t.Columns[i].Name == name {
			return &t.Columns[i]
		}
	}
	return nil
}

// IsUnique reports whether the columns (in any order) form a unique key.
func (t *Table) IsUnique(cols []string) bool {
	for _, k := range t.UniqueKeys {
		if sameSet(k, cols) {
			return true
		}
	}
	return false
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	m := map[string]int{}
	for _, x := range a {
		m[x]++
	}
	for _, x := range b {
		if m[x] == 0 {
			return false
		}
		m[x]--
	}
	return true
}

// Referrers are the other tables with an FK to t (self references not counted).
func (t *Table) Referrers() []string {
	return distinct(t.In, func(f *FK) (string, bool) { return f.Child, !f.Self() })
}

// Parents are the other tables t has an FK to (self references not counted).
func (t *Table) Parents() []string {
	return distinct(t.Out, func(f *FK) (string, bool) { return f.Parent, !f.Self() })
}

func (t *Table) HasSelfReference() bool {
	for _, f := range t.Out {
		if f.Self() {
			return true
		}
	}
	return false
}

func distinct(fks []*FK, pick func(*FK) (string, bool)) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range fks {
		if n, ok := pick(f); ok && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// fmtCount writes 47645 as "47,645".
func fmtCount(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := n < 0
	if neg {
		s = s[1:]
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		s = "-" + s
	}
	return s
}

func (t *Table) RowsText() string {
	if !t.RowsKnown {
		return "?"
	}
	return fmtCount(t.Rows)
}
