package main

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// What happens with child rows whose virtual FK points to nothing.
const (
	OrphansLeaveOut = "leave_out"
	OrphansCopy     = "copy"
	OrphansSetNull  = "set_null"
)

var orphanOptions = []string{OrphansLeaveOut, OrphansCopy, OrphansSetNull}

func orphanLabel(o string) string {
	switch o {
	case OrphansCopy:
		return "Copy anyway"
	case OrphansSetNull:
		return "Set NULL"
	default:
		return "Leave out"
	}
}

func orphanLabels() []string {
	out := make([]string, len(orphanOptions))
	for i, o := range orphanOptions {
		out[i] = orphanLabel(o)
	}
	return out
}

func orphanFromLabel(l string) string {
	for _, o := range orphanOptions {
		if orphanLabel(o) == l {
			return o
		}
	}
	return OrphansLeaveOut
}

// Issue is one finding of a validation; Error blocks saving, a warning does not.
type Issue struct {
	Error bool
	Msg   string
}

type Issues []Issue

func (is *Issues) err(format string, a ...any) {
	*is = append(*is, Issue{true, fmt.Sprintf(format, a...)})
}
func (is *Issues) warn(format string, a ...any) {
	*is = append(*is, Issue{false, fmt.Sprintf(format, a...)})
}

func (is Issues) HasError() bool {
	for _, i := range is {
		if i.Error {
			return true
		}
	}
	return false
}

func (is Issues) String() string {
	var b strings.Builder
	for _, i := range is {
		if i.Error {
			b.WriteString("✗  ")
		} else {
			b.WriteString("⚠  ")
		}
		b.WriteString(i.Msg + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// SplitColumns turns "a, b ,c" into [a b c].
func SplitColumns(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ValidateVirtualFK checks a virtual FK against the catalog and the other virtual FKs.
// oldName is the name of the virtual FK being edited ("" for a new one).
func ValidateVirtualFK(c *Catalog, v VirtualFK, others []VirtualFK, oldName string) Issues {
	var is Issues

	switch {
	case strings.TrimSpace(v.Name) == "":
		is.err("Enter a name")
	case len(v.Name) > maxIdentLen:
		is.err("Name is longer than %d characters", maxIdentLen)
	}
	for _, o := range others {
		if o.Name == v.Name && o.Name != oldName {
			is.err("There is already a virtual FK named %q", v.Name)
		}
	}
	for _, f := range c.FKs {
		if f.Name == v.Name {
			is.err("%q is the name of a real foreign key", v.Name)
		}
	}

	child, parent := c.Tables[v.Child], c.Tables[v.Parent]
	if child == nil {
		is.err("Child table %q does not exist", v.Child)
	}
	if parent == nil {
		is.err("Parent table %q does not exist", v.Parent)
	}
	if child == nil || parent == nil {
		return is
	}

	checkCols := func(t *Table, cols []string, what string) bool {
		ok := true
		if len(cols) == 0 {
			is.err("Enter the %s column(s)", what)
			return false
		}
		seen := map[string]bool{}
		for _, col := range cols {
			if t.Column(col) == nil {
				is.err("Table %s has no column %q", t.Name, col)
				ok = false
			}
			if seen[col] {
				is.err("Column %q is listed twice", col)
				ok = false
			}
			seen[col] = true
		}
		return ok
	}
	okChild := checkCols(child, v.ChildColumns, "child")
	okParent := checkCols(parent, v.ParentColumns, "parent")
	if !okChild || !okParent {
		return is
	}
	if len(v.ChildColumns) != len(v.ParentColumns) {
		is.err("%d child column(s) but %d parent column(s)", len(v.ChildColumns), len(v.ParentColumns))
		return is
	}

	for i := range v.ChildColumns {
		cc, pc := child.Column(v.ChildColumns[i]), parent.Column(v.ParentColumns[i])
		switch {
		case cc.Type == pc.Type:
		case typeFamily(cc.Type) != "" && typeFamily(cc.Type) == typeFamily(pc.Type):
			is.warn("%s.%s is %s but %s.%s is %s", v.Child, cc.Name, cc.Type, v.Parent, pc.Name, pc.Type)
		default:
			is.err("Types do not match: %s.%s is %s, %s.%s is %s", v.Child, cc.Name, cc.Type, v.Parent, pc.Name, pc.Type)
		}
	}

	if !parent.IsUnique(v.ParentColumns) {
		is.warn("%s(%s) is not a unique key: one child row may match several parent rows",
			v.Parent, strings.Join(v.ParentColumns, ", "))
	}

	for _, f := range c.FKs {
		if f.Child == v.Child && f.Parent == v.Parent && sameList(f.ChildCols, v.ChildColumns) && sameList(f.ParentCols, v.ParentColumns) {
			is.warn("This is the same relationship as the real foreign key %q", f.Name)
		}
	}
	for _, o := range others {
		if o.Name != oldName && o.Child == v.Child && o.Parent == v.Parent &&
			sameList(o.ChildColumns, v.ChildColumns) && sameList(o.ParentColumns, v.ParentColumns) &&
			o.Condition == v.Condition {
			is.warn("Virtual FK %q already defines this relationship", o.Name)
		}
	}

	if strings.Contains(v.Condition, ";") {
		is.err("The condition may not contain ';'")
	}
	switch v.Orphans {
	case OrphansLeaveOut, OrphansCopy:
	case OrphansSetNull:
		for _, col := range v.ChildColumns {
			if child.Column(col).NotNull {
				is.err("Orphans cannot be set to NULL: %s.%s is NOT NULL", v.Child, col)
			}
		}
	default:
		is.err("Unknown orphan option %q", v.Orphans)
	}
	return is
}

func sameList(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// typeFamily groups types that can be compared without surprises.
func typeFamily(t string) string {
	base := t
	if i := strings.IndexByte(base, '('); i >= 0 {
		base = base[:i]
	}
	switch strings.TrimSpace(base) {
	case "smallint", "integer", "bigint":
		return "int"
	case "text", "character varying", "character", "varchar", "char", "name":
		return "text"
	case "numeric", "decimal":
		return "numeric"
	}
	return ""
}

// ---------------------------------------------------------------- orphans

// quoteIdent quotes a PostgreSQL identifier.
func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// OrphanSQL counts child rows (matching the condition, with all FK columns filled)
// and how many of them have no parent row. Run it in a READ ONLY transaction:
// the condition is SQL typed by the user.
func OrphanSQL(cat *Catalog, v VirtualFK) string {
	var notNull, match []string
	for i, cc := range v.ChildColumns {
		notNull = append(notNull, "c."+quoteIdent(cc)+" IS NOT NULL")
		match = append(match, "p."+quoteIdent(v.ParentColumns[i])+" = c."+quoteIdent(cc))
	}
	where := strings.Join(notNull, " AND ")
	if cond := strings.TrimSpace(v.Condition); cond != "" {
		where = "(" + cond + ") AND " + where
	}
	return fmt.Sprintf(`SELECT count(*) FILTER (WHERE NOT EXISTS (SELECT 1 FROM %s p WHERE %s)) AS orphans,
       count(*) AS total
FROM %s c
WHERE %s`,
		cat.Q(v.Parent), strings.Join(match, " AND "), cat.Q(v.Child), where)
}

// ---------------------------------------------------------------- suggestions

// VFKSuggestion is a virtual FK proposed from column names.
type VFKSuggestion struct {
	Key    string // used to remember a rejection
	V      VirtualFK
	Reason string
}

// SuggestionKey identifies a relationship independent of its name.
func SuggestionKey(child string, childCols []string, parent string, parentCols []string) string {
	return fmt.Sprintf("%s(%s)->%s(%s)", child, strings.Join(childCols, ","), parent, strings.Join(parentCols, ","))
}

var vfkNameChars = regexp.MustCompile(`[^a-z0-9_]+`)

// SuggestVirtualFKs looks for columns like customer_id or currency_code that are
// not part of any FK and match a table with a single-column unique key.
func SuggestVirtualFKs(c *Catalog, existing []VirtualFK, rejected []string) []VFKSuggestion {
	covered := map[string]bool{} // "table.column" already in a real or virtual FK
	for _, f := range c.FKs {
		for _, col := range f.ChildCols {
			covered[f.Child+"."+col] = true
		}
	}
	for _, v := range existing {
		for _, col := range v.ChildColumns {
			covered[v.Child+"."+col] = true
		}
	}
	isRejected := map[string]bool{}
	for _, r := range rejected {
		isRejected[r] = true
	}
	usedNames := map[string]bool{}
	for _, v := range existing {
		usedNames[v.Name] = true
	}
	for _, f := range c.FKs {
		usedNames[f.Name] = true
	}

	var out []VFKSuggestion
	for _, tn := range c.Names {
		t := c.Tables[tn]
		for _, col := range t.Columns {
			if covered[tn+"."+col.Name] || col.Generated != "" {
				continue
			}
			var base, keyName string
			switch {
			case strings.HasSuffix(col.Name, "_id"):
				base, keyName = strings.TrimSuffix(col.Name, "_id"), "id"
			case strings.HasSuffix(col.Name, "_code"):
				base, keyName = strings.TrimSuffix(col.Name, "_code"), "code"
			default:
				continue
			}
			parent := findTableFor(c, base, t.Schema)
			if parent == nil {
				continue
			}
			key := findKeyColumn(parent, keyName, col.Name)
			if key == nil {
				continue
			}
			if parent == t && key.Name == col.Name {
				continue // the column is the table's own unique key (employees.employee_code), not a reference
			}
			if col.Type != key.Type && (typeFamily(col.Type) == "" || typeFamily(col.Type) != typeFamily(key.Type)) {
				continue
			}
			k := SuggestionKey(tn, []string{col.Name}, parent.Name, []string{key.Name})
			if isRejected[k] {
				continue
			}
			rel := t.Rel
			if rel == "" {
				rel = tn
			}
			name := uniqueName(vfkNameChars.ReplaceAllString(strings.ToLower(rel+"_"+col.Name), "_")+"_vfk", usedNames)
			usedNames[name] = true
			out = append(out, VFKSuggestion{
				Key: k,
				V: VirtualFK{Name: name, Child: tn, ChildColumns: []string{col.Name},
					Parent: parent.Name, ParentColumns: []string{key.Name}, Orphans: OrphansLeaveOut},
				Reason: fmt.Sprintf("%s.%s looks like it refers to %s.%s", tn, col.Name, parent.Name, key.Name),
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// findTableFor finds a table for a name like "billing_address": it tries
// billing_address(es/s), then address(es/s). With several schemas a table in
// the child's own schema wins; otherwise the name must be unique.
func findTableFor(c *Catalog, base, schema string) *Table {
	words := strings.Split(base, "_")
	for k := 0; k < len(words); k++ {
		w := strings.Join(words[k:], "_")
		if w == "" {
			continue
		}
		forms := []string{w, w + "s", w + "es"}
		if strings.HasSuffix(w, "y") {
			forms = append(forms, strings.TrimSuffix(w, "y")+"ies")
		}
		for _, f := range forms {
			if t := c.FindRel(f, schema); t != nil {
				return t
			}
		}
	}
	return nil
}

// findKeyColumn returns a single-column unique key of t named keyName or colName.
func findKeyColumn(t *Table, keyName, colName string) *Column {
	for _, k := range t.UniqueKeys {
		if len(k) == 1 && (k[0] == keyName || k[0] == colName) {
			return t.Column(k[0])
		}
	}
	return nil
}

func uniqueName(name string, used map[string]bool) string {
	if len(name) > maxIdentLen {
		name = name[:maxIdentLen]
	}
	if !used[name] {
		return name
	}
	for i := 2; ; i++ {
		suffix := fmt.Sprintf("_%d", i)
		n := name
		if len(n)+len(suffix) > maxIdentLen {
			n = n[:maxIdentLen-len(suffix)]
		}
		if !used[n+suffix] {
			return n + suffix
		}
	}
}
