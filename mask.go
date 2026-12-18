package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
)

// The masking engine (stages M2–M4, see docs/design/masking-design.md). Every masked column becomes a
// SQL expression in the COPY on the source, so unmasked values never leave the
// source server. The expressions call small functions that the tool creates as
// temporary functions in the source session (pg_temp), before the read-only
// snapshot starts. They use a random Build key: same input + same key = same
// output in every table of one Build; a new key every Build.
//
// The key is loaded into a temporary table with COPY (COPY data is never part of
// a statement text, so it does not show up in pg_stat_activity or the server log)
// and is joined into the copy query; it is never stored, shown or logged.

// maskPending are methods that exist in the policy and the Masking tab but are
// applied in a later stage; until then these columns are copied unmasked.
// (Empty since stage M4: every method is applied.)
var maskPending = map[string]string{}

// wholeValue methods work on the whole value of an array column, the others
// per element.
var wholeValue = map[string]bool{"null": true, "fixed": true, "shuffle": true}

// Status of a column in a Build.
const (
	MaskMasked       = "masked"
	MaskKept         = "kept"
	MaskNotSensitive = "not sensitive"
	MaskNotApplied   = "not applied"
	MaskNoRule       = "no rule"
)

// MaskColumn is the masking decision for one copied column (also the audit line).
type MaskColumn struct {
	Table    string         `json:"table"`
	Column   string         `json:"column"`
	Type     string         `json:"type"`
	Category string         `json:"category,omitempty"`
	Method   string         `json:"method,omitempty"`
	Locale   string         `json:"locale,omitempty"`
	Options  map[string]any `json:"options,omitempty"`
	Status   string         `json:"status"`
	Note     string         `json:"note,omitempty"`
	Via      string         `json:"via,omitempty"`       // key group: the column whose rule this one follows
	KeyGroup string         `json:"key_group,omitempty"` // key group: its leading column (also set on the leader)
	// Effective are the options as applied, including the defaults (for the audit).
	Effective map[string]any `json:"effective_options,omitempty"`
	// Partial: the method only masks part of a value (scrub, JSON without an
	// allowlist): reported as "partially masked" (release.go).
	Partial bool  `json:"partial,omitempty"`
	Rows    int64 `json:"rows"`

	expr func(v string) string // masked SQL for the original expression v
}

func (c *MaskColumn) ID() string { return c.Table + "." + c.Column }

// Masker implements Transformer.
type Masker struct {
	fs      string // schema of the functions and the key table: pg_temp (tests: a normal schema)
	key     []byte
	byTable map[string]map[string]*MaskColumn
	byID    map[string]*MaskColumn
	Columns []*MaskColumn // every column with a rule, a detected category or a key group rule, sorted
	cat     *Catalog
	pol     *MaskPolicy
	shuffle map[string]bool // tables with shuffled columns
}

// Lookup returns the decision for "table.column" (nil = not sensitive, no rule).
func (m *Masker) Lookup(id string) *MaskColumn { return m.byID[id] }

func isKeyMethod(method string) bool { return method == "key_map" || method == "key_hash" }

// NewMasker decides per column what happens in this Build. copied tells which
// tables are copied (not Ignore). cols may be nil (no detection done).
func NewMasker(cat *Catalog, cols map[string]*ColInfo, prof *Profile, pol *MaskPolicy, copied func(string) bool, fnSchema string) (*Masker, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("creating the Build key: %w", err)
	}
	m := &Masker{fs: fnSchema, key: key, byTable: map[string]map[string]*MaskColumn{}, byID: map[string]*MaskColumn{},
		cat: cat, pol: pol, shuffle: map[string]bool{}}
	info := map[string]*ColInfo{} // every copied column
	dbLocale := "NL"
	var locs *LocaleSet
	if pol != nil {
		locs = pol.Locales
	}
	if pol != nil && pol.Locale != "" {
		dbLocale = pol.Locale
	}
	if prof.Locale != "" {
		dbLocale = prof.Locale
	}
	for _, tn := range cat.Names {
		if !copied(tn) {
			continue
		}
		t := cat.Tables[tn]
		for _, c := range t.Columns {
			if c.Generated != "" {
				continue
			}
			id := tn + "." + c.Name
			ci := cols[id]
			if ci == nil {
				ci = &ColInfo{Table: tn, Column: c.Name, Type: c.Type, Family: typeFamilyOf(c.Type), NotNull: c.NotNull}
			}
			info[id] = ci
			r, has := prof.ColumnRules[id]
			if !has && ci.Category == "" {
				continue
			}
			mc := &MaskColumn{Table: tn, Column: c.Name, Type: c.Type, Category: ci.Category}
			m.Columns = append(m.Columns, mc)
			m.byID[id] = mc
			if !has {
				mc.Status, mc.Note = MaskNoRule, "sensitive-looking, no rule"
				continue
			}
			mc.Method, mc.Options = r.Method, r.Options
			mi := methodByName(r.Method)
			switch {
			case r.Method == "keep":
				mc.Status, mc.Note = MaskKept, r.Reason
				continue
			case r.Method == "not_sensitive":
				mc.Status = MaskNotSensitive
				continue
			case mi == nil:
				mc.Status, mc.Note = MaskNotApplied, "unknown method "+r.Method
				continue
			case isKeyMethod(r.Method):
				continue // decided per key group below (Status stays "")
			case ci.Key && !mi.KeySafe:
				mc.Status, mc.Note = MaskNotApplied, "key column ("+ci.KeyReason+"): "+mi.Label+" is not allowed on keys"
				continue
			case maskPending[r.Method] != "":
				mc.Status, mc.Note = MaskNotApplied, mi.Label+" is applied from stage "+maskPending[r.Method]+"; copied unmasked"
				continue
			}
			if !methodAllowed(mi, ci.Family) {
				mc.Status, mc.Note = MaskNotApplied, mi.Label+" does not fit type "+c.Type
				continue
			}
			if mi.NoNull && c.NotNull {
				mc.Status, mc.Note = MaskNotApplied, "column is NOT NULL"
				continue
			}
			// locale: column rule, else database (profile), else policy
			loc := dbLocale
			if r.Locale != "" {
				loc = r.Locale
			}
			mc.Locale = loc
			if !usesLocale(r.Method) {
				mc.Locale = ""
			} else if !locs.Known(loc) {
				mc.Status, mc.Note = MaskNotApplied, "locale "+loc+" is not available (no valid locales/"+loc+".json); copied unmasked"
				continue
			}
			locExpr := quoteLiteral(loc)
			if r.LocaleFrom != "" {
				if t.Column(r.LocaleFrom) == nil {
					mc.Note = "locale_from: no column " + r.LocaleFrom + " in " + tn + ", locale " + loc + " used"
				} else {
					mc.Locale = fmt.Sprintf("from %s (else %s)", r.LocaleFrom, loc)
					locExpr = localeFromExpr(col("c", r.LocaleFrom), loc, locs)
				}
			}
			unique := false
			for _, uk := range t.UniqueKeys {
				if len(uk) == 1 && uk[0] == c.Name {
					unique = true
				}
			}
			if ef := elemFamily(ci.Family); ef != "" && !wholeValue[r.Method] {
				// arrays: the method per element, the order of the elements stays
				inner := m.exprFor(r.Method, r.Options, ef, strings.TrimSuffix(c.Type, "[]"), locExpr, false)
				typ := c.Type
				mc.expr = func(v string) string {
					return fmt.Sprintf("CASE WHEN (%s) IS NULL THEN NULL ELSE coalesce((SELECT array_agg(%s ORDER BY ptbe.o) FROM unnest(%s) WITH ORDINALITY ptbe(e, o)), '{}')::%s END",
						v, inner("ptbe.e"), v, typ)
				}
			} else {
				mc.expr = m.exprFor(r.Method, r.Options, ci.Family, c.Type, locExpr, unique)
			}
			if r.Method == "shuffle" {
				m.shuffle[tn] = true
			}
			mc.Effective = effectiveOptions(r.Method, r.Options, ci.Family, c.Type, unique)
			mc.Status = MaskMasked
			if partialMasking(r.Method, r.Options) {
				mc.Partial = true
				mc.Note = partialNote(r.Method)
			}
			if r.Reason != "" && r.Method != "keep" {
				mc.Note = strings.TrimPrefix(mc.Note+"; "+r.Reason, "; ") // e.g. the policy's fallback
			}
			if optBool(r.Options, "counter") && counterAllowed(r.Method, ci.Family) {
				mc.Note = strings.TrimPrefix(mc.Note+"; counter: every value unique", "; ")
			} else if n := uniqueNote(r.Method, ci.Family); unique && n != "" {
				mc.Note = strings.TrimPrefix(mc.Note+"; "+n, "; ")
			} else if unique && canCollide[r.Method] {
				note := "column is UNIQUE and " + mi.Label + " can produce duplicates: the Build fails and rolls back if one occurs"
				mc.Note = strings.TrimPrefix(mc.Note+"; "+note, "; ")
			}
			if m.byTable[tn] == nil {
				m.byTable[tn] = map[string]*MaskColumn{}
			}
			m.byTable[tn][c.Name] = mc
		}
	}
	// Shuffled columns of one table use the same random order: their values move
	// together (worth knowing when several are shuffled).
	for tn := range m.shuffle {
		var sh []*MaskColumn
		for _, mc := range m.byTable[tn] {
			if mc.Method == "shuffle" {
				sh = append(sh, mc)
			}
		}
		if len(sh) > 1 {
			for _, mc := range sh {
				mc.Note = strings.TrimPrefix(mc.Note+"; shuffled together with the other shuffled columns of "+tn, "; ")
			}
		}
	}
	m.applyKeyGroups(cat, prof, info)
	sort.Slice(m.Columns, func(i, j int) bool { return m.Columns[i].ID() < m.Columns[j].ID() })
	return m, nil
}

// effectiveOptions gives the options of a (non-key) method as they are applied,
// with the defaults filled in (the same defaults as in exprFor).
func effectiveOptions(method string, o map[string]any, family, typ string, unique bool) map[string]any {
	if optBool(o, "counter") && counterAllowed(method, family) {
		return map[string]any{"counter": "every value, zero-padded, in a random order"}
	}
	if unique && uniqueSafe(method, family) {
		if method == "type4type" {
			return map[string]any{"unique": "one-to-one"}
		}
		return map[string]any{"unique": "equal values numbered"}
	}
	switch method {
	case "fake_email":
		n := 6
		if unique {
			n = 16
		}
		return map[string]any{"domain": optStr(o, "domain", "example.invalid"), "hash_chars": n}
	case "partial":
		return map[string]any{"keep_first": optInt(o, "keep_first", 0), "keep_last": optInt(o, "keep_last", 4), "mask_char": optStr(o, "mask_char", "*")}
	case "hash":
		return map[string]any{"length": min(max(optInt(o, "length", 32), 8), 64)}
	case "fixed":
		if v, ok := o["value"]; ok && v != nil {
			return map[string]any{"value": v}
		}
		return map[string]any{"value": "(default for the type)"}
	case "noise":
		scale := typeScale(typ)
		if scale < 0 {
			scale = optInt(o, "round", 2)
		}
		return map[string]any{"percent": optFloat(o, "percent", 10), "decimals": scale}
	case "date_shift":
		return map[string]any{"days": max(optInt(o, "days", 30), 1)}
	case "date_truncate":
		to := optStr(o, "to", "year")
		if to != "month" && to != "day" {
			to = "year"
		}
		return map[string]any{"to": to}
	case "json":
		if allow, ok := jsonAllowList(o); ok {
			if len(allow) == 0 {
				return map[string]any{"allowlist": "none (every value replaced)"}
			}
			return map[string]any{"allowlist": allow}
		}
		if p, _ := o["paths"].(map[string]any); len(p) > 0 {
			return map[string]any{"paths": p}
		}
		return map[string]any{"paths": "all strings"}
	}
	return nil
}

// ---------------------------------------------------------------- key groups (M3)

// applyKeyGroups handles key_map / key_hash. Columns linked by foreign keys
// (real and virtual, per column of composite keys) form a key group. A rule on
// one column applies to the whole group: the same function with the same Build
// key gives the same output for the same value, so references stay intact.
func (m *Masker) applyKeyGroups(cat *Catalog, prof *Profile, info map[string]*ColInfo) {
	parent := map[string]string{}
	var find func(string) string
	find = func(x string) string {
		if p, ok := parent[x]; ok && p != x {
			r := find(p)
			parent[x] = r
			return r
		}
		return x
	}
	union := func(a, b string) {
		if ra, rb := find(a), find(b); ra != rb {
			if ra < rb {
				parent[rb] = ra
			} else {
				parent[ra] = rb
			}
		}
	}
	link := func(child string, ccols []string, par string, pcols []string) {
		for i := range ccols {
			if i < len(pcols) {
				union(child+"."+ccols[i], par+"."+pcols[i])
			}
		}
	}
	for _, f := range cat.FKs {
		if cat.Internal(f) {
			link(f.Child, f.ChildCols, f.Parent, f.ParentCols)
		}
	}
	for _, v := range prof.VirtualFKs {
		link(v.Child, v.ChildColumns, v.Parent, v.ParentColumns)
	}
	groups := map[string][]string{}
	for id := range info {
		r := find(id)
		groups[r] = append(groups[r], id)
	}
	roots := make([]string, 0, len(groups))
	for r := range groups {
		roots = append(roots, r)
	}
	sort.Strings(roots)

	for _, root := range roots {
		members := groups[root]
		sort.Strings(members)
		var rules, keeps []*MaskColumn
		for _, id := range members {
			mc := m.byID[id]
			switch {
			case mc == nil:
			case isKeyMethod(mc.Method) && mc.Status == "":
				rules = append(rules, mc)
			case mc.Method == "keep":
				keeps = append(keeps, mc)
			}
		}
		if len(rules) == 0 {
			continue
		}
		sigs := map[string]bool{}
		for _, r := range rules {
			sigs[ruleSignature(r.Method, r.Options)] = true
		}
		if len(sigs) > 1 || (len(keeps) > 0 && len(members) > 1) {
			var list []string
			for _, r := range append(append([]*MaskColumn{}, rules...), keeps...) {
				list = append(list, r.ID()+" ("+r.Method+")")
			}
			sort.Strings(list)
			for _, r := range rules {
				r.Status, r.Note = MaskNotApplied, "conflicting rules in key group: "+strings.Join(list, ", ")+"; copied unmasked"
			}
			continue
		}
		// The rule on the primary key leads (shown as "masked via" on the others).
		sort.SliceStable(rules, func(i, j int) bool {
			pi := info[rules[i].ID()] != nil && info[rules[i].ID()].KeyReason == "primary key"
			pj := info[rules[j].ID()] != nil && info[rules[j].ID()].KeyReason == "primary key"
			return pi && !pj
		})
		src := rules[0]
		g := keyGroupSettings(src, members, info)
		g.locale = m.groupLocale(prof, src.ID())
		failed := ""
		for _, id := range members {
			if why := keyFit(src.Method, info[id], g); why != "" {
				failed = id + ": " + why
				break
			}
		}
		if failed != "" {
			for _, r := range rules {
				r.Status, r.Note = MaskNotApplied, "key group: "+failed+"; copied unmasked"
			}
			continue
		}
		for _, id := range members {
			ci := info[id]
			mc := m.byID[id]
			if mc == nil {
				mc = &MaskColumn{Table: ci.Table, Column: ci.Column, Type: ci.Type, Category: ci.Category}
				m.Columns = append(m.Columns, mc)
				m.byID[id] = mc
			}
			own := isKeyMethod(mc.Method) && mc.Status == ""
			if !own {
				if mc.Method != "" && mc.Method != "not_sensitive" {
					mc.Note = "own rule " + mc.Method + " replaced: the key group follows " + src.ID()
				} else {
					mc.Note = ""
				}
				mc.Via = src.ID()
			}
			mc.Method, mc.Options, mc.Locale, mc.Status = src.Method, src.Options, "", MaskMasked
			if len(members) > 1 {
				mc.KeyGroup = src.ID()
			}
			mc.Effective = g.effective(src.Method)
			mc.expr = m.keyExpr(src.Method, g, ci.Family, ci.Type)
			if m.byTable[ci.Table] == nil {
				m.byTable[ci.Table] = map[string]*MaskColumn{}
			}
			m.byTable[ci.Table][ci.Column] = mc
		}
	}
}

// groupLocale is the locale of a key group: the leading column's own locale,
// else the profile's, else the policy's.
func (m *Masker) groupLocale(prof *Profile, id string) string {
	if prof != nil {
		if r, ok := prof.ColumnRules[id]; ok && r.Locale != "" {
			return r.Locale
		}
		if prof.Locale != "" {
			return prof.Locale
		}
	}
	if m.pol != nil && m.pol.Locale != "" {
		return m.pol.Locale
	}
	return "NL"
}

func ruleSignature(method string, o map[string]any) string {
	b, _ := json.Marshal(o)
	return method + " " + string(b)
}

// keyGroup are the settings shared by all columns of a key group.
type keyGroup struct {
	format string // key_map: bsn, iban, national_id or "" (generic)
	locale string // key_map national_id: which country's rules come first
	hexLen int    // key_hash
	email  bool   // key_hash: u_<hash>@domain
	domain string
}

// effective gives the key group settings for the audit.
func (g keyGroup) effective(method string) map[string]any {
	if method == "key_hash" {
		e := map[string]any{"length": g.hexLen}
		if g.email {
			e["form"], e["domain"] = "email", g.domain
		}
		return e
	}
	f := g.format
	if f == "" {
		f = "generic"
	}
	return map[string]any{"format": f}
}

func (g keyGroup) hashLen() int {
	if g.email {
		return 2 + g.hexLen + 1 + len(g.domain)
	}
	return g.hexLen
}

func keyGroupSettings(src *MaskColumn, members []string, info map[string]*ColInfo) keyGroup {
	g := keyGroup{
		format: optStr(src.Options, "format", ""),
		hexLen: min(max(optInt(src.Options, "length", 24), 16), 64),
		domain: optStr(src.Options, "domain", "example.invalid"),
		email:  optStr(src.Options, "form", "") == "email",
	}
	cats := map[string]bool{}
	for _, id := range members {
		if ci := info[id]; ci != nil && ci.Category != "" {
			cats[ci.Category] = true
		}
	}
	if g.format == "" || g.format == "auto" {
		switch {
		case cats["bsn"]:
			g.format = "bsn"
		case cats["iban"]:
			g.format = "iban"
		case cats["national_id"]:
			g.format = "national_id"
		default:
			g.format = ""
		}
	}
	if cats["email"] && optStr(src.Options, "form", "") == "" {
		g.email = true
	}
	return g
}

// typeLength returns n for character varying(n) / character(n), else 0.
func typeLength(typ string) int {
	t := strings.ToLower(typ)
	if !strings.HasPrefix(t, "character") && !strings.HasPrefix(t, "varchar") && !strings.HasPrefix(t, "char") {
		return 0
	}
	i := strings.IndexByte(t, '(')
	if i < 0 {
		return 0
	}
	var n int
	fmt.Sscanf(t[i+1:], "%d", &n)
	return n
}

// keyFit explains why a key method cannot be used on a column ("" = it can).
func keyFit(method string, ci *ColInfo, g keyGroup) string {
	switch method {
	case "key_map":
		t := strings.ToLower(ci.Type)
		switch {
		case ci.Family == "text":
			return ""
		case ci.Family == "number" && !strings.HasPrefix(t, "money") && (typeScale(t) >= 0 || t == "numeric"):
			return "" // integers and numeric (not real / double precision / money)
		}
		return "Key: one-to-one map does not support type " + ci.Type
	case "key_hash":
		if ci.Family != "text" {
			return "Key: long hash needs a text column, not " + ci.Type
		}
		if n := typeLength(ci.Type); n > 0 && n < g.hashLen() {
			return fmt.Sprintf("type %s is too short for a hash of %d characters", ci.Type, g.hashLen())
		}
		return ""
	}
	return "not a key method"
}

func (m *Masker) keyExpr(method string, g keyGroup, family, typ string) func(string) string {
	f := func(name string) string { return m.fs + ".ptb_" + name }
	num := "false"
	if family == "number" {
		num = "true"
	}
	cast := func(e string) string { return "(" + e + ")::" + typ }
	vt := func(v string) string { return "(" + v + ")::text" }
	if method == "key_hash" {
		return func(v string) string {
			return cast(fmt.Sprintf("%s(%s, ptbk.k, %d, %t, %s)", f("key_hash"), vt(v), g.hexLen, g.email, quoteLiteral(g.domain)))
		}
	}
	switch g.format {
	case "bsn":
		return func(v string) string { return cast(fmt.Sprintf("%s(%s, ptbk.k, %s)", f("key_bsn"), vt(v), num)) }
	case "iban":
		return func(v string) string { return cast(fmt.Sprintf("%s(%s, ptbk.k, %s)", f("key_iban"), vt(v), num)) }
	case "national_id":
		return func(v string) string {
			return cast(fmt.Sprintf("%s(%s, ptbk.k, %s, %s)", f("key_nid"), vt(v), num, quoteLiteral(g.locale)))
		}
	}
	return func(v string) string { return cast(fmt.Sprintf("%s(%s, ptbk.k, 'key_map', %s)", f("fpe"), vt(v), num)) }
}

// localeFromExpr picks the locale per row from a country column (the aliases
// of the locales: NL, Nederland, Germany, ...), else def.
func localeFromExpr(column, def string, set *LocaleSet) string {
	var b strings.Builder
	b.WriteString("CASE")
	for _, loc := range set.Codes() {
		l := set.Get(loc)
		if l == nil || len(l.Aliases) == 0 {
			continue
		}
		q := make([]string, len(l.Aliases))
		for i, a := range l.Aliases {
			q[i] = quoteLiteral(a)
		}
		fmt.Fprintf(&b, " WHEN upper(btrim(%s::text)) IN (%s) THEN '%s'", column, strings.Join(q, ","), loc)
	}
	fmt.Fprintf(&b, " ELSE %s END", quoteLiteral(def))
	return b.String()
}

// numberedKind: methods that are unique-safe on a UNIQUE text column by numbering
// equal masked values (1.4.3), and where the number goes (ptb_nth).
var numberedKind = map[string]string{
	"fake_first_name": "name", "fake_last_name": "name", "fake_full_name": "name",
	"fake_street": "name", "fake_city": "name", "fake_address": "name",
	"fake_company": "company", "fake_username": "login",
}

// uniqueSafe: on a UNIQUE column of this family the method gives no duplicates
// (numbered, or Type4Type in its one-to-one form), so it is kept there.
func uniqueSafe(method, family string) bool {
	return family == "text" && (numberedKind[method] != "" || method == "type4type")
}

// uniqueNote: how a unique-safe method keeps a UNIQUE column unique ("" = not).
func uniqueNote(method, family string) string {
	switch {
	case !uniqueSafe(method, family):
		return ""
	case method == "type4type":
		return "one-to-one: column is UNIQUE"
	default:
		return "column is UNIQUE: equal values get a number"
	}
}

// canCollide: methods that can map different values to the same output.
var canCollide = map[string]bool{
	"fake_first_name": true, "fake_last_name": true, "fake_full_name": true, "fake_phone": true,
	"fake_street": true, "fake_house_number": true, "fake_postcode": true, "fake_city": true,
	"fake_address": true, "fake_company": true, "fake_username": true, "fake_iban": true, "fake_bsn": true, "fake_ip": true, "partial": true,
	"fake_national_id": true, "null": true, "fixed": true, "noise": true, "date_shift": true, "date_truncate": true,
	"type4type": true,
}

// usesLocale: methods whose output depends on the locale.
func usesLocale(method string) bool {
	return strings.HasPrefix(method, "fake_") || method == "scrub" || method == "json"
}

func methodFits(mi *MethodInfo, family string) bool {
	for _, t := range mi.Types {
		if t == "any" || t == family {
			return true
		}
	}
	return false
}

// Active reports whether any column is masked in this Build.
func (m *Masker) Active() bool { return len(m.byTable) > 0 }

// ColumnExpr implements Transformer.
func (m *Masker) ColumnExpr(table, column, expr string) string {
	if mc := m.byTable[table][column]; mc != nil {
		return mc.expr(expr)
	}
	return expr
}

// FromExtra joins the key table into the copy query of tables with masked
// columns. For shuffle it adds the window ptbw: the copied rows in a random order
// (keyed hash of the primary key, or of the row position without one).
func (m *Masker) FromExtra(table string) string {
	if len(m.byTable[table]) == 0 {
		return ""
	}
	out := " CROSS JOIN " + m.fs + ".ptb_key ptbk"
	if m.shuffle[table] {
		var pk []string
		if t := m.cat.Tables[table]; t != nil {
			for _, c := range t.PK {
				pk = append(pk, col("c", c))
			}
		}
		if len(pk) == 0 {
			pk = []string{"c.ctid"}
		}
		out += fmt.Sprintf("\nWINDOW ptbw AS (ORDER BY %s.ptb_u(ptbk.k, %s, ROW(%s)::text), %s)",
			m.fs, quoteLiteral("shuffle:"+table), strings.Join(pk, ", "), strings.Join(pk, ", "))
	}
	return out
}

// PreviewSQL reads up to n rows of a table with the original and the masked
// value of each column (as text): taken from the first 200 rows, rows with the
// most filled-in values first.
func (m *Masker) PreviewSQL(table string, cols []string, n int) string {
	t := m.cat.Tables[table]
	only := "ONLY "
	if t.Partitioned {
		only = ""
	}
	var sel, nn []string
	for _, c := range cols {
		sel = append(sel, fmt.Sprintf("(%s)::text, (%s)::text", col("c", c), m.ColumnExpr(table, c, col("c", c))))
		nn = append(nn, col("c", c))
	}
	return fmt.Sprintf("SELECT %s\nFROM (SELECT * FROM %s%s LIMIT 200) c%s\nORDER BY num_nonnulls(%s) DESC\nLIMIT %d",
		strings.Join(sel, ", "), only, m.cat.Q(table), m.FromExtra(table), strings.Join(nn, ", "), n)
}

// methodAllowed: the method fits the column type (arrays: see MethodsFor).
func methodAllowed(mi *MethodInfo, family string) bool {
	if elemFamily(family) != "" {
		for _, m := range MethodsFor(family, false, false) {
			if m.Name == mi.Name {
				return true
			}
		}
		return false
	}
	return methodFits(mi, family)
}

func (m *Masker) RowFilter(string) func([]byte) []byte { return nil }

// Counts per status.
func (m *Masker) Counts() map[string]int {
	out := map[string]int{}
	for _, c := range m.Columns {
		out[c.Status]++
	}
	return out
}

// PartialCount is the number of partially masked columns (scrub, JSON without an allowlist).
func (m *Masker) PartialCount() int {
	n := 0
	for _, c := range m.Columns {
		if c.Partial && c.Status == MaskMasked {
			n++
		}
	}
	return n
}

// Warnings lists the columns that need the DBA's attention.
func (m *Masker) Warnings() []string {
	var out []string
	for _, c := range m.Columns {
		switch {
		case c.Status == MaskNoRule:
			out = append(out, fmt.Sprintf("%s (%s): sensitive-looking, no rule: copied unmasked", c.ID(), c.Category))
		case c.Status == MaskNotApplied:
			out = append(out, fmt.Sprintf("%s: %s", c.ID(), c.Note))
		case c.Status == MaskMasked && c.Note != "":
			out = append(out, fmt.Sprintf("%s: %s", c.ID(), c.Note))
		}
	}
	return out
}

// ---------------------------------------------------------------- expressions

func optFloat(o map[string]any, name string, def float64) float64 {
	switch v := o[name].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case json.Number:
		if f, err := v.Float64(); err == nil {
			return f
		}
	case string:
		var f float64
		if _, err := fmt.Sscan(v, &f); err == nil {
			return f
		}
	}
	return def
}

func optInt(o map[string]any, name string, def int) int {
	return int(math.Round(optFloat(o, name, float64(def))))
}

// optBool: an option that is true (JSON true, or the text "true").
func optBool(o map[string]any, name string) bool {
	switch v := o[name].(type) {
	case bool:
		return v
	case string:
		return v == "true"
	}
	return false
}

// counterAllowed: the method can get a counter (option "counter").
func counterAllowed(method, family string) bool {
	return (family == "text" || family == "") && numberedKind[method] != ""
}

// withCounter returns a copy of the options with the counter on or off.
func withCounter(o map[string]any, on bool) map[string]any {
	out := map[string]any{}
	for k, v := range o {
		if k != "counter" {
			out[k] = v
		}
	}
	if on {
		out["counter"] = true
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func optStr(o map[string]any, name, def string) string {
	if v, ok := o[name]; ok && v != nil {
		if s := fmt.Sprint(v); s != "" {
			return s
		}
	}
	return def
}

// typeScale is the number of decimals a numeric type keeps (-1 = not fixed).
func typeScale(typ string) int {
	t := strings.ToLower(typ)
	switch {
	case strings.HasPrefix(t, "smallint"), strings.HasPrefix(t, "integer"), strings.HasPrefix(t, "bigint"):
		return 0
	case strings.HasPrefix(t, "numeric("), strings.HasPrefix(t, "decimal("):
		var p, s int
		if n, _ := fmt.Sscanf(t[strings.IndexByte(t, '(')+1:], "%d,%d", &p, &s); n == 2 {
			return s
		}
		return 0
	case strings.HasPrefix(t, "money"):
		return 2
	}
	return -1
}

// intTypeMax is the largest value of an integer type ("" = no integer type).
func intTypeMax(typ string) string {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "smallint", "int2":
		return "32767"
	case "integer", "int", "int4":
		return "2147483647"
	case "bigint", "int8":
		return "9223372036854775807"
	}
	return ""
}

// exprFor returns the SQL that masks the original expression v. The result is
// cast back to the column type (for text types with a length, PostgreSQL then
// cuts values that are too long instead of failing).
func (m *Masker) exprFor(method string, o map[string]any, family, typ, loc string, unique bool) func(string) string {
	f := func(name string) string { return m.fs + ".ptb_" + name }
	cast := func(e string) string {
		switch family {
		case "text", "number", "date", "inet", "json":
			return "(" + e + ")::" + typ
		}
		return e
	}
	vt := func(v string) string { return "(" + v + ")::text" }
	if kind := numberedKind[method]; kind != "" && family == "text" && optBool(o, "counter") {
		// counter: every value gets a number, in a random order fixed by the Build
		// key (not the order of the originals: that would tell their sort order)
		maxlen := typeLength(typ)
		return func(v string) string {
			b := cast(fmt.Sprintf("%s(%s, ptbk.k, %s)", f(method), vt(v), loc))
			return cast(fmt.Sprintf("%s(%s, row_number() OVER (ORDER BY %s(ptbk.k, 'counter', %s), %s), length((count(*) OVER ())::text), %s, %d)",
				f("counter"), b, f("u"), vt(v), v, quoteLiteral(kind), maxlen))
		}
	}
	if unique && family == "text" {
		if kind := numberedKind[method]; kind != "" {
			// unique-safe: equal masked values get a number (ptb_nth), in the order
			// of the original values, so the same data gives the same result
			maxlen := typeLength(typ)
			return func(v string) string {
				b := cast(fmt.Sprintf("%s(%s, ptbk.k, %s)", f(method), vt(v), loc))
				stem := "(" + b + ")::text"
				if maxlen > 0 {
					// room for " 999999": see ptb_nth
					stem = fmt.Sprintf("rtrim(left(%s, %d))", stem, maxlen-7)
				}
				return cast(fmt.Sprintf("%s(%s, row_number() OVER (PARTITION BY %s ORDER BY %s), %s, %d, %s)",
					f("nth"), b, stem, v, quoteLiteral(kind), maxlen, stem))
			}
		}
		if method == "type4type" {
			// unique-safe: the one-to-one form (a permutation within the format)
			return func(v string) string { return cast(fmt.Sprintf("%s(%s, ptbk.k, 'type4type', false)", f("fpe"), vt(v))) }
		}
	}
	switch method {
	case "fake_first_name", "fake_last_name", "fake_full_name", "fake_phone", "fake_street",
		"fake_house_number", "fake_postcode", "fake_city", "fake_address", "fake_company", "fake_iban", "fake_bsn", "fake_ip",
		"fake_national_id", "fake_username":
		return func(v string) string { return cast(fmt.Sprintf("%s(%s, ptbk.k, %s)", f(method), vt(v), loc)) }
	case "fake_email":
		domain := optStr(o, "domain", "example.invalid")
		n := 6
		if unique {
			n = 16 // 64 bits: duplicates practically impossible
		}
		return func(v string) string {
			return cast(fmt.Sprintf("%s(%s, ptbk.k, %s, %s, %d)", f(method), vt(v), loc, quoteLiteral(domain), n))
		}
	case "partial":
		kf, kl := optInt(o, "keep_first", 0), optInt(o, "keep_last", 4)
		ch := optStr(o, "mask_char", "*")
		return func(v string) string {
			return cast(fmt.Sprintf("%s(%s, %d, %d, %s)", f("partial"), vt(v), kf, kl, quoteLiteral(ch)))
		}
	case "hash":
		n := min(max(optInt(o, "length", 32), 8), 64)
		return func(v string) string { return cast(fmt.Sprintf("%s(ptbk.k, 'hash', %s, %d)", f("hex"), vt(v), n)) }
	case "type4type":
		num, bound := family == "number", "NULL"
		if num {
			if b := intTypeMax(typ); b != "" {
				bound = b
			}
		}
		return func(v string) string {
			return cast(fmt.Sprintf("%s(%s, ptbk.k, %t, %s)", f("type4type"), vt(v), num, bound))
		}
	case "null":
		return func(string) string { return "NULL" }
	case "fixed":
		val, ok := o["value"]
		lit := map[string]string{"text": "masked", "number": "0", "date": "2000-01-01", "inet": "192.0.2.1", "json": "{}"}[family]
		if elemFamily(family) != "" {
			lit = "{}"
		}
		if ok && val != nil {
			lit = fmt.Sprint(val)
		}
		return func(string) string { return cast(quoteLiteral(lit)) }
	case "noise":
		pct := optFloat(o, "percent", 10)
		scale := typeScale(typ)
		if scale < 0 {
			scale = optInt(o, "round", 2)
		}
		return func(v string) string {
			return cast(fmt.Sprintf("%s((%s)::numeric, ptbk.k, %g, %d)", f("noise"), v, pct, scale))
		}
	case "date_shift":
		days := max(optInt(o, "days", 30), 1)
		return func(v string) string {
			return cast(fmt.Sprintf("(%s) + %s(ptbk.k, %s, %d) * interval '1 day'", v, f("shift_days"), vt(v), days))
		}
	case "scrub":
		return func(v string) string { return cast(fmt.Sprintf("%s(%s, ptbk.k, %s)", f("scrub"), vt(v), loc)) }
	case "lorem":
		return func(v string) string { return cast(fmt.Sprintf("%s(%s, ptbk.k)", f("lorem"), vt(v))) }
	case "shuffle":
		// the value of the next row in the random order (the last row gets the
		// first one): a permutation of the copied values of this table
		return func(v string) string {
			return fmt.Sprintf("CASE WHEN row_number() OVER ptbw = count(*) OVER () THEN first_value(%s) OVER ptbw ELSE lead(%s) OVER ptbw END", v, v)
		}
	case "json":
		if allow, ok := jsonAllowList(o); ok {
			keep := jsonAllowSQL(allow)
			return func(v string) string {
				return cast(fmt.Sprintf("%s((%s)::jsonb, %s, ptbk.k, '')", f("json_allow"), v, keep))
			}
		}
		paths := jsonPaths(o)
		return func(v string) string {
			if len(paths) == 0 {
				return cast(fmt.Sprintf("%s((%s)::jsonb, ptbk.k, %s, '')", f("json_auto"), v, loc))
			}
			x := "(" + v + ")::jsonb"
			for _, p := range paths {
				x = fmt.Sprintf("%s(%s, %s, %s, ptbk.k, %s)", f("json_path"), x, p.path, quoteLiteral(p.method), loc)
			}
			return cast(x)
		}
	case "date_truncate":
		to := optStr(o, "to", "year")
		if to != "month" && to != "day" {
			to = "year"
		}
		return func(v string) string { return cast(fmt.Sprintf("date_trunc(%s, %s)", quoteLiteral(to), v)) }
	}
	return func(v string) string { return v }
}

type jsonPathRule struct{ path, method string }

// jsonPaths reads the option "paths": {"$.contact.email": "fake_email", ...}.
func jsonPaths(o map[string]any) []jsonPathRule {
	m, _ := o["paths"].(map[string]any)
	var out []jsonPathRule
	for p, meth := range m {
		parts := strings.Split(strings.TrimPrefix(strings.TrimPrefix(p, "$"), "."), ".")
		q := make([]string, 0, len(parts))
		for _, x := range parts {
			if x != "" {
				q = append(q, quoteLiteral(x))
			}
		}
		if len(q) == 0 {
			continue
		}
		out = append(out, jsonPathRule{path: "ARRAY[" + strings.Join(q, ",") + "]::text[]", method: fmt.Sprint(meth)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

// jsonAllowList gives the allowlist of a json rule (option "allow": the paths
// that are kept; every other string becomes filler text, every other number
// NULL). ok is false when the rule has no allowlist (automatic or paths).
func jsonAllowList(o map[string]any) (paths []string, ok bool) {
	v, ok := o["allow"]
	if !ok {
		return nil, false
	}
	switch list := v.(type) {
	case []any:
		for _, x := range list {
			paths = append(paths, normAllowPath(fmt.Sprint(x)))
		}
	case []string:
		for _, x := range list {
			paths = append(paths, normAllowPath(x))
		}
	}
	sort.Strings(paths)
	return paths, true
}

// normAllowPath writes a path as $.a.b ("$" = the whole document).
func normAllowPath(p string) string {
	p = strings.TrimSpace(p)
	p = strings.TrimPrefix(strings.TrimPrefix(p, "$"), ".")
	if p == "" {
		return "$"
	}
	return "$." + p
}

// jsonAllowSQL is the allowlist as an SQL array: the keys of a path joined with
// chr(31), so a key with a dot in it stays one key ("" = the whole document).
func jsonAllowSQL(paths []string) string {
	if len(paths) == 0 {
		return "'{}'::text[]"
	}
	var items []string
	for _, p := range paths {
		rest := strings.TrimPrefix(strings.TrimPrefix(p, "$"), ".")
		if rest == "" {
			items = append(items, "''")
			continue
		}
		var parts []string
		for _, k := range strings.Split(rest, ".") {
			parts = append(parts, quoteLiteral(k))
		}
		items = append(items, strings.Join(parts, " || chr(31) || "))
	}
	return "ARRAY[" + strings.Join(items, ", ") + "]::text[]"
}

// jsonMethods can be applied to a string inside JSON (by key name or path).
var jsonMethods = map[string]bool{
	"fake_first_name": true, "fake_last_name": true, "fake_full_name": true, "fake_email": true, "fake_phone": true,
	"fake_street": true, "fake_house_number": true, "fake_postcode": true, "fake_city": true, "fake_address": true,
	"fake_company": true, "fake_iban": true, "fake_bsn": true, "fake_national_id": true, "fake_ip": true, "partial": true, "hash": true, "null": true,
	"scrub": true, "lorem": true, "keep": true, "not_sensitive": true,
}

// jsonKeySQL builds ptb_json_key: the method for a JSON key, from the policy's
// name detectors (the same patterns as for column names).
//
// Testing a key against the detector patterns takes about 30 µs (one large
// regular expression, and PostgreSQL keeps only 32 compiled ones), which made
// the json method slow: every key of every document was tested again. A
// document set has few distinct keys, so the answer is kept per key for the
// rest of the transaction in a session variable (set_config, local: nothing
// is written, and it is gone after the Build). After jsonKeyCacheMax distinct
// keys (e.g. documents with IDs as keys) the rest is tested without caching.
func (m *Masker) jsonKeySQL() string {
	var b strings.Builder
	var pats, whens []string
	if m.pol != nil {
		for _, d := range m.pol.NameDetectors {
			if d.TablePattern != "" {
				continue
			}
			meth := m.pol.Categories[d.Category].Method
			if !jsonMethods[meth] {
				continue
			}
			pats = append(pats, "(?:"+d.Pattern+")")
			whens = append(whens, fmt.Sprintf("\n    WHEN key ~* %s THEN %s", quoteLiteral(d.Pattern), quoteLiteral(meth)))
		}
	}
	b.WriteString("CREATE FUNCTION " + m.fs + ".ptb_json_key(key text) RETURNS text\nLANGUAGE plpgsql IMMUTABLE STRICT AS\n")
	b.WriteString("$$ DECLARE n text := 'ptb_jk.k' || md5(key); r text := current_setting(n, true); c int;\nBEGIN\n")
	b.WriteString("  IF r LIKE 'm:%' THEN\n    RETURN substr(r, 3); -- known key\n  END IF;\n")
	b.WriteString("  r := CASE")
	if len(pats) > 0 {
		// one combined test first: most keys match no detector
		fmt.Fprintf(&b, "\n    WHEN key !~* %s THEN ''", quoteLiteral(strings.Join(pats, "|")))
	}
	b.WriteString(strings.Join(whens, ""))
	b.WriteString("\n    ELSE '' END;\n")
	fmt.Fprintf(&b, "  c := coalesce(nullif(current_setting('ptb_jk.count', true), ''), '0')::int;\n  IF c < %d THEN\n", jsonKeyCacheMax)
	b.WriteString("    PERFORM set_config(n, 'm:' || r, true), set_config('ptb_jk.count', (c + 1)::text, true);\n  END IF;\n")
	b.WriteString("  RETURN r;\nEND $$")
	return b.String()
}

// jsonKeyCacheMax: distinct JSON keys remembered per Build (see jsonKeySQL).
const jsonKeyCacheMax = 10000

// ---------------------------------------------------------------- session setup

// SetupSQL creates the key table and the masking functions; run it in the
// source session before the snapshot starts, then load the key (KeyCopy).
func (m *Masker) SetupSQL() []string {
	var set *LocaleSet
	if m.pol != nil {
		set = m.pol.Locales
	}
	nl, de, uk := set.Get("NL"), set.Get("DE"), set.Get("UK")
	bankNums := make([]string, len(nl.BankCodes))
	for i, b := range nl.BankCodes {
		var s strings.Builder
		for _, ch := range b {
			fmt.Fprintf(&s, "%d", ch-'A'+10)
		}
		bankNums[i] = s.String()
	}
	pairs := []string{
		"@.", m.fs + ".",
		"{FIRST}", textArrayLit(nl.FirstNames), "{LAST}", textArrayLit(nl.LastNames),
		"{STREET}", textArrayLit(nl.Streets), "{CITY}", textArrayLit(nl.Cities),
		"{FIRSTMAIL}", textArrayLit(mailParts(nl.FirstNames)), "{LASTMAIL}", textArrayLit(mailParts(nl.LastNames)),
		"{BANKS}", textArrayLit(nl.BankCodes), "{BANKNUMS}", textArrayLit(bankNums),
		"{FIRST_DE}", textArrayLit(de.FirstNames), "{LAST_DE}", textArrayLit(de.LastNames), "{STREET_DE}", textArrayLit(de.Streets), "{CITY_DE}", textArrayLit(de.Cities),
		"{FIRSTMAIL_DE}", textArrayLit(mailParts(de.FirstNames)), "{LASTMAIL_DE}", textArrayLit(mailParts(de.LastNames)),
		"{FIRST_UK}", textArrayLit(uk.FirstNames), "{LAST_UK}", textArrayLit(uk.LastNames), "{STREET_UK}", textArrayLit(uk.Streets), "{CITY_UK}", textArrayLit(uk.Cities),
		"{FIRSTMAIL_UK}", textArrayLit(mailParts(uk.FirstNames)), "{LASTMAIL_UK}", textArrayLit(mailParts(uk.LastNames)),
		"{COWORDS}", textArrayLit(nl.CompanyWords), "{COWORDS_DE}", textArrayLit(de.CompanyWords), "{COWORDS_UK}", textArrayLit(uk.CompanyWords),
		"{COFORMS}", textArrayLit(nl.CompanyForms), "{COFORMS_DE}", textArrayLit(de.CompanyForms), "{COFORMS_UK}", textArrayLit(uk.CompanyForms),
		"{UKAREAS}", textArrayLit(uk.PostcodeAreas), "{NINOPREFIXES}", textArrayLit(ninoPrefixes()),
		"{DEBANKS}", textArrayLit(de.BankCodes), "{UKBANKS}", textArrayLit(uk.BankCodes),
	}
	pairs = append(pairs, m.customLocaleSQL(set.Custom())...)
	r := strings.NewReplacer(pairs...)
	out := []string{"CREATE TABLE " + m.fs + ".ptb_key (k bytea NOT NULL)"}
	out = append(out, checkScrubPatternsSQL(set.Custom())...)
	for _, s := range maskFunctionsSQL {
		out = append(out, r.Replace(s))
	}
	out = append(out, m.jsonKeySQL())
	for _, s := range maskJSONSQL {
		out = append(out, r.Replace(s))
	}
	return out
}

func textArrayLit(list []string) string {
	q := make([]string, len(list))
	for i, s := range list {
		q[i] = quoteLiteral(s)
	}
	return "ARRAY[" + strings.Join(q, ",") + "]"
}

// customLocaleSQL: the {C_...} parts of the masking functions for the locales
// of locale files (none: all empty, so the functions are those of NL, DE, UK).
func (m *Masker) customLocaleSQL(locs []*Locale) []string {
	fn := func(name string) string { return m.fs + ".ptb_" + name }
	parts := map[string]*strings.Builder{}
	for _, k := range []string{"C_FIRST", "C_LAST", "C_FULL", "C_STREET", "C_CITY", "C_CODES", "C_COFORMS", "C_LASTS", "C_COWORDS",
		"C_FIRSTMAIL", "C_LASTMAIL", "C_PHONE", "C_POSTCODE", "C_HOUSE", "C_HOUSE_END", "C_ADDRESS", "C_IBANCC", "C_IBANLOC", "C_IBAN",
		"C_NATID", "C_SCRUB"} {
		parts[k] = &strings.Builder{}
	}
	w := func(k, format string, a ...any) { fmt.Fprintf(parts[k], format, a...) }
	ibanSeen := map[string]bool{"NL": true, "DE": true, "GB": true}
	var houses []string
	for _, l := range locs {
		c, f := quoteLiteral(l.Code), l.Formats
		pick := func(list []string, salt string) string {
			return fmt.Sprintf("%s(%s, k, '%s', v)", fn("pick"), textArrayLit(list), salt)
		}
		w("C_FIRST", "\n  WHEN %s THEN %s", c, pick(l.FirstNames, "first"))
		w("C_LAST", "\n  WHEN %s THEN %s", c, pick(l.LastNames, "last"))
		w("C_FULL", "\n  WHEN %s THEN %s || ' ' || %s", c, pick(l.FirstNames, "full_f"), pick(l.LastNames, "full_l"))
		w("C_STREET", "\n  WHEN %s THEN %s", c, pick(l.Streets, "street"))
		w("C_CITY", "\n  WHEN %s THEN %s", c, pick(l.Cities, "city"))
		w("C_CODES", ", %s", c)
		w("C_COFORMS", " WHEN %s THEN %s", c, textArrayLit(l.CompanyForms))
		w("C_LASTS", " WHEN %s THEN %s", c, textArrayLit(l.LastNames))
		w("C_COWORDS", " WHEN %s THEN %s", c, textArrayLit(l.CompanyWords))
		w("C_FIRSTMAIL", " WHEN %s THEN %s", c, textArrayLit(mailParts(l.FirstNames)))
		w("C_LASTMAIL", " WHEN %s THEN %s", c, textArrayLit(mailParts(l.LastNames)))
		w("C_PHONE", "\n  ELSIF loc = %s THEN", c)
		if f.PhoneInternational != "" {
			w("C_PHONE", "\n    IF v LIKE '+%%' THEN\n      RETURN %s(%s, k, 'phone', v);\n    END IF;", fn("pattern"), quoteLiteral(f.PhoneInternational))
		}
		w("C_PHONE", "\n    RETURN %s(%s, k, 'phone', v);", fn("pattern"), quoteLiteral(f.Phone))
		w("C_POSTCODE", "\n  ELSIF loc = %s THEN\n    RETURN %s(%s, k, 'postcode', v);", c, fn("pattern"), quoteLiteral(f.Postcode))
		if mm := reRange.FindStringSubmatch(f.HouseNumber); mm != nil {
			lo, hi := atoi(mm[1]), atoi(mm[2])
			houses = append(houses, fmt.Sprintf(" WHEN %s THEN (%d + %s(k, 'house', v) %% %d)::text", c, lo, fn("u"), hi-lo+1))
		}
		if f.Address != "" {
			w("C_ADDRESS", "\n  WHEN loc = %s THEN %s", c, addressSQL(f.Address, fn))
		}
		if ib := f.IBAN; ib != nil && !ibanSeen[ib.Country] {
			ibanSeen[ib.Country] = true
			w("C_IBANCC", ", %s", quoteLiteral(ib.Country))
			w("C_IBANLOC", " WHEN %s THEN %s", c, quoteLiteral(ib.Country))
			bban := quoteLiteral(ib.BBAN)
			if len(ib.Banks) > 0 {
				bban = fmt.Sprintf("replace(%s, '{bank}', (%s)[1 + (u %% %d)::int])", bban, textArrayLit(ib.Banks), len(ib.Banks))
			}
			w("C_IBAN", "\n  ELSIF cc = %s THEN\n    bban := %s(%s, k, 'iban', v);", quoteLiteral(ib.Country), fn("pattern"), bban)
		}
		if id := f.NationalID; id != nil {
			w("C_NATID", "\n  WHEN %s THEN %s(v, k, %s, %s)", c, fn("natid_pattern"), quoteLiteral(id.Pattern), quoteLiteral(id.Check))
		}
		if len(l.Scrub) > 0 {
			w("C_SCRUB", "  IF loc = %s THEN\n", c)
			for _, sc := range l.Scrub {
				p := quoteLiteral(sc.Pattern)
				w("C_SCRUB", "    IF r ~ %s THEN\n      FOREACH m IN ARRAY %s(r, %s) LOOP\n        r := replace(r, m, %s(m, %s, k, loc));\n      END LOOP;\n    END IF;\n",
					p, fn("matches"), p, fn("json_str"), quoteLiteral(sc.As))
			}
			w("C_SCRUB", "  END IF;\n")
		}
	}
	if len(houses) > 0 {
		w("C_HOUSE", "CASE loc%s ELSE ", strings.Join(houses, ""))
		w("C_HOUSE_END", " END")
	}
	var out []string
	for k, b := range parts {
		out = append(out, "{"+k+"}", b.String())
	}
	return out
}

// addressSQL: an address template ({street} {number}, {postcode} {city}) as SQL.
func addressSQL(tpl string, fn func(string) string) string {
	calls := map[string]string{
		"{street}":   fn("fake_street") + "(v, k, loc)",
		"{number}":   fn("fake_house_number") + "(v, k, loc)",
		"{postcode}": fn("fake_postcode") + "(v || ' ', k, loc)",
		"{city}":     fn("fake_city") + "(v, k, loc)",
	}
	var parts []string
	rest := tpl
	for rest != "" {
		i := strings.IndexByte(rest, '{')
		if i < 0 {
			parts = append(parts, quoteLiteral(rest))
			break
		}
		if i > 0 {
			parts = append(parts, quoteLiteral(rest[:i]))
		}
		j := strings.IndexByte(rest[i:], '}')
		tok := rest[i : i+j+1]
		parts = append(parts, calls[tok])
		rest = rest[i+j+1:]
	}
	return strings.Join(parts, " || ")
}

// checkScrubPatternsSQL tests the scrub patterns of the locale files before
// the Build starts, so a wrong pattern gives a clear message.
func checkScrubPatternsSQL(locs []*Locale) []string {
	var out []string
	for _, l := range locs {
		for i, sc := range l.Scrub {
			out = append(out, fmt.Sprintf("DO $ptb$ BEGIN PERFORM '' ~ %s; EXCEPTION WHEN others THEN "+
				"RAISE EXCEPTION 'locale file %s.json, scrub pattern %d: %%', SQLERRM; END $ptb$", quoteLiteral(sc.Pattern), l.Code, i+1))
		}
	}
	return out
}

// mailParts turns names into lower-case a-z for email addresses ("van der Meer" → "vandermeer").
func mailParts(names []string) []string {
	fold := strings.NewReplacer("ë", "e", "é", "e", "è", "e", "ï", "i", "ö", "oe", "ü", "ue", "ç", "c",
		"ä", "ae", "ß", "ss", "ş", "s", "ı", "i", "ć", "c", "à", "a", "â", "a", "ê", "e", "î", "i", "ô", "o", "û", "u")
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' {
				return r
			}
			return -1
		}, fold.Replace(strings.ToLower(n)))
	}
	return out
}

// KeyCopy returns the COPY statement and its data that load the Build key.
func (m *Masker) KeyCopy() (sql, data string) {
	return "COPY " + m.fs + ".ptb_key (k) FROM STDIN", `\\x` + hex.EncodeToString(m.key) + "\n"
}

// Speed matters (tens of millions of rows): the small SQL functions are not
// STRICT, so PostgreSQL can inline them into the copy query; NULL still gives
// NULL because every branch uses v. Functions that need one hash value several
// times are plpgsql (STRICT). Salts keep the methods independent: the same input
// gives unrelated first and last names.
var maskFunctionsSQL = []string{
	// 56 bits of the keyed hash as a non-negative bigint
	`CREATE FUNCTION @.ptb_u(k bytea, salt text, v text) RETURNS bigint
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE h bytea := sha256(k || convert_to(salt || ':' || v, 'UTF8'));
BEGIN
  RETURN (get_byte(h, 0)::bigint << 48) | (get_byte(h, 1)::bigint << 40) | (get_byte(h, 2)::bigint << 32) |
    (get_byte(h, 3)::bigint << 24) | (get_byte(h, 4)::bigint << 16) | (get_byte(h, 5)::bigint << 8) | get_byte(h, 6);
END $$`,

	`CREATE FUNCTION @.ptb_hex(k bytea, salt text, v text, n int) RETURNS text
LANGUAGE sql IMMUTABLE AS
$$ SELECT left(encode(sha256(k || convert_to(salt || ':' || v, 'UTF8')), 'hex'), n) $$`,

	`CREATE FUNCTION @.ptb_pick(a text[], k bytea, salt text, v text) RETURNS text
LANGUAGE sql IMMUTABLE AS
$$ SELECT a[1 + (@.ptb_u(k, salt, v) % cardinality(a))::int] $$`,

	// Values made from a pattern of a locale file: # a digit, @ a capital
	// letter, anything else stays; random per value (salt) from the Build key.
	`CREATE FUNCTION @.ptb_pattern(p text, k bytea, salt text, v text) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE h bytea := sha256(k || convert_to(salt || ':pattern:' || v, 'UTF8')); j int := 0; blk int := 0;
  r int; c text; res text := '';
BEGIN
  FOR i IN 1..length(p) LOOP
    c := substr(p, i, 1);
    IF c = '#' OR c = '@' THEN
      IF j / 16 > blk THEN
        h := sha256(h || k);
        blk := j / 16;
      END IF;
      r := get_byte(h, 2 * (j % 16)) * 256 + get_byte(h, 2 * (j % 16) + 1);
      res := res || CASE c WHEN '#' THEN chr(48 + r % 10) ELSE chr(65 + r % 26) END;
      j := j + 1;
    ELSE
      res := res || c;
    END IF;
  END LOOP;
  RETURN res;
END $$`,

	// National ID of a locale file: the pattern, then the check digit (the last
	// digit) of the chosen check: none, luhn, nl_bsn (11-check) or de_steuer_id.
	`CREATE FUNCTION @.ptb_natid_pattern(v text, k bytea, p text, chk text) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE s text := @.ptb_pattern(p, k, 'natid', v); d text := regexp_replace(s, '[^0-9]', '', 'g');
  n int := length(d); sm int := 0; x int; c int;
BEGIN
  IF chk = 'luhn' AND n >= 2 THEN
    FOR i IN 1..n - 1 LOOP
      x := substr(d, n - i, 1)::int;
      IF i % 2 = 1 THEN
        x := x * 2;
        IF x > 9 THEN
          x := x - 9;
        END IF;
      END IF;
      sm := sm + x;
    END LOOP;
    d := left(d, n - 1) || ((10 - sm % 10) % 10)::text;
  ELSIF chk = 'nl_bsn' AND n = 9 THEN
    IF left(d, 1) = '0' THEN
      d := '1' || substr(d, 2);
    END IF;
    LOOP
      sm := 0;
      FOR i IN 1..8 LOOP
        sm := sm + substr(d, i, 1)::int * (10 - i);
      END LOOP;
      EXIT WHEN sm % 11 < 10;
      d := left(d, 7) || ((substr(d, 8, 1)::int + 1) % 10)::text || right(d, 1);
    END LOOP;
    d := left(d, 8) || (sm % 11)::text;
  ELSIF chk = 'de_steuer_id' AND n = 11 THEN
    IF left(d, 1) = '0' THEN
      d := '1' || substr(d, 2);
    END IF;
    d := left(d, 10) || @.ptb_steuer_check(left(d, 10))::text;
  END IF;
  RETURN @.ptb_put_digits(s, d);
END $$`,

	// Locales: NL, DE, UK (and those of locale files); anything else ("neutral")
	// gives hex-like values.
	`CREATE FUNCTION @.ptb_fake_first_name(v text, k bytea, loc text) RETURNS text
LANGUAGE sql IMMUTABLE AS
$$ SELECT CASE loc WHEN 'NL' THEN @.ptb_pick({FIRST}, k, 'first', v)
  WHEN 'DE' THEN @.ptb_pick({FIRST_DE}, k, 'first', v)
  WHEN 'UK' THEN @.ptb_pick({FIRST_UK}, k, 'first', v){C_FIRST} ELSE 'first_' || @.ptb_hex(k, 'first', v, 6) END $$`,

	`CREATE FUNCTION @.ptb_fake_last_name(v text, k bytea, loc text) RETURNS text
LANGUAGE sql IMMUTABLE AS
$$ SELECT CASE loc WHEN 'NL' THEN @.ptb_pick({LAST}, k, 'last', v)
  WHEN 'DE' THEN @.ptb_pick({LAST_DE}, k, 'last', v)
  WHEN 'UK' THEN @.ptb_pick({LAST_UK}, k, 'last', v){C_LAST} ELSE 'last_' || @.ptb_hex(k, 'last', v, 6) END $$`,

	`CREATE FUNCTION @.ptb_fake_full_name(v text, k bytea, loc text) RETURNS text
LANGUAGE sql IMMUTABLE AS
$$ SELECT CASE loc WHEN 'NL' THEN @.ptb_pick({FIRST}, k, 'full_f', v) || ' ' || @.ptb_pick({LAST}, k, 'full_l', v)
  WHEN 'DE' THEN @.ptb_pick({FIRST_DE}, k, 'full_f', v) || ' ' || @.ptb_pick({LAST_DE}, k, 'full_l', v)
  WHEN 'UK' THEN @.ptb_pick({FIRST_UK}, k, 'full_f', v) || ' ' || @.ptb_pick({LAST_UK}, k, 'full_l', v){C_FULL}
  ELSE 'name_' || @.ptb_hex(k, 'full', v, 6) END $$`,

	// company names: a surname, a trade word and the legal form; the legal form of
	// the original (B.V., GmbH, Ltd, ...) is kept, otherwise one of the locale is used
	`CREATE FUNCTION @.ptb_fake_company(v text, k bytea, loc text) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE sfx text := substring(v from '(?i)[\s,]((b\.?v\.?|n\.?v\.?|v\.?o\.?f\.?|c\.?v\.?|bvba|vzw|asbl|srl|sprl|sa|sarl|sas|gmbh\s*&\s*co\.?\s*kg|gmbh|ag|kg|ohg|ug|e\.\s?k\.|ltd\.?|limited|plc|llp|llc|inc\.?|corp\.?))$');
BEGIN
  IF loc NOT IN ('NL', 'DE', 'UK'{C_CODES}) THEN
    RETURN 'company_' || @.ptb_hex(k, 'company', v, 6);
  END IF;
  IF sfx IS NULL THEN
    sfx := @.ptb_pick(CASE loc WHEN 'NL' THEN {COFORMS} WHEN 'DE' THEN {COFORMS_DE}{C_COFORMS} ELSE {COFORMS_UK} END, k, 'co_s', v);
  END IF;
  RETURN @.ptb_pick(CASE loc WHEN 'NL' THEN {LAST} WHEN 'DE' THEN {LAST_DE}{C_LASTS} ELSE {LAST_UK} END, k, 'co_l', v) || ' ' ||
    @.ptb_pick(CASE loc WHEN 'NL' THEN {COWORDS} WHEN 'DE' THEN {COWORDS_DE}{C_COWORDS} ELSE {COWORDS_UK} END, k, 'co_w', v) || ' ' || sfx;
END $$`,

	// logins (1.4.3): a fake first and last name in the shape of the original:
	// jjansen, jan.jansen, j.jansen or jansen.j; a login like an email address
	// gets @example.invalid; an all-capitals login stays in capitals
	`CREATE FUNCTION @.ptb_fake_username(v text, k bytea, loc text) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE f text; l text; u text; at boolean := position('@' in v) > 0; b text := split_part(v, '@', 1);
BEGIN
  IF loc NOT IN ('NL', 'DE', 'UK'{C_CODES}) THEN
    u := 'user_' || @.ptb_hex(k, 'user', v, 6);
  ELSE
    f := @.ptb_pick(CASE loc WHEN 'NL' THEN {FIRSTMAIL} WHEN 'DE' THEN {FIRSTMAIL_DE}{C_FIRSTMAIL} ELSE {FIRSTMAIL_UK} END, k, 'user_f', v);
    l := @.ptb_pick(CASE loc WHEN 'NL' THEN {LASTMAIL} WHEN 'DE' THEN {LASTMAIL_DE}{C_LASTMAIL} ELSE {LASTMAIL_UK} END, k, 'user_l', v);
    u := CASE
      WHEN b ~ '^[^.]{2,}[.][^.]$' THEN l || '.' || left(f, 1)
      WHEN b ~ '^[^.][.][^.]{2,}$' THEN left(f, 1) || '.' || l
      WHEN b ~ '^[^.]{2,}[.][^.]{2,}$' THEN f || '.' || l
      ELSE left(f, 1) || l END;
  END IF;
  IF b = upper(b) AND b <> lower(b) THEN
    u := upper(u);
  END IF;
  RETURN u || CASE WHEN at THEN '@example.invalid' ELSE '' END;
END $$`,

	// unique-safe masking (1.4.3): the n-th row of a group of equal masked values
	// on a UNIQUE column. The first keeps its value, the next get a number: before
	// the legal form for a company, attached for a login (before the @), else
	// " n" at the end. With a length limit (maxlen) the groups are made on the
	// stem (the value cut to leave room for " 999999"): when the numbered value
	// does not fit, it is the stem with the number, so values of different groups
	// never meet.
	`CREATE FUNCTION @.ptb_nth(v text, n bigint, kind text, maxlen int, stem text) RETURNS text
LANGUAGE plpgsql IMMUTABLE AS
$$ DECLARE head text := v; tail text := ''; num text; r text;
BEGIN
  IF v IS NULL OR n IS NULL OR n <= 1 THEN
    RETURN v;
  END IF;
  num := CASE WHEN kind = 'login' THEN n::text ELSE ' ' || n END;
  IF kind = 'login' AND position('@' in v) > 0 THEN
    head := split_part(v, '@', 1);
    tail := substr(v, length(head) + 1);
  ELSIF kind = 'company' THEN
    tail := coalesce(substring(v from '(?i)([\s,]+(?:b\.?v\.?|n\.?v\.?|v\.?o\.?f\.?|c\.?v\.?|bvba|vzw|asbl|srl|sprl|sa|sarl|sas|gmbh\s*&\s*co\.?\s*kg|gmbh|ag|kg|ohg|ug|e\.\s?k\.|ltd\.?|limited|plc|llp|llc|inc\.?|corp\.?))$'), '');
    head := left(v, length(v) - length(tail));
  END IF;
  r := head || num || tail;
  IF maxlen > 0 AND length(r) > maxlen THEN
    r := stem || num;
    IF length(r) > maxlen THEN
      r := right(n::text, maxlen); -- a very short column: only the number fits
    END IF;
  END IF;
  RETURN r;
END $$`,

	// counter (1.4.3, an option per column): every value gets a number, zero-padded
	// to width (the digits of the number of copied rows), at the same place as
	// ptb_nth puts it; with a length limit the text before it is shortened.
	`CREATE FUNCTION @.ptb_counter(v text, n bigint, width int, kind text, maxlen int) RETURNS text
LANGUAGE plpgsql IMMUTABLE AS
$$ DECLARE head text := v; tail text := ''; num text;
BEGIN
  IF v IS NULL OR n IS NULL THEN
    RETURN v;
  END IF;
  num := lpad(n::text, greatest(width, length(n::text)), '0');
  IF kind <> 'login' THEN
    num := ' ' || num;
  END IF;
  IF kind = 'login' AND position('@' in v) > 0 THEN
    head := split_part(v, '@', 1);
    tail := substr(v, length(head) + 1);
  ELSIF kind = 'company' THEN
    tail := coalesce(substring(v from '(?i)([\s,]+(?:b\.?v\.?|n\.?v\.?|v\.?o\.?f\.?|c\.?v\.?|bvba|vzw|asbl|srl|sprl|sa|sarl|sas|gmbh\s*&\s*co\.?\s*kg|gmbh|ag|kg|ohg|ug|e\.\s?k\.|ltd\.?|limited|plc|llp|llc|inc\.?|corp\.?))$'), '');
    head := left(v, length(v) - length(tail));
  END IF;
  IF maxlen > 0 AND length(head) + length(num) + length(tail) > maxlen THEN
    head := rtrim(left(head, greatest(maxlen - length(num) - length(tail), 0)));
    IF length(head) + length(num) + length(tail) > maxlen THEN
      RETURN right(num, maxlen); -- a very short column: only the counter fits
    END IF;
  END IF;
  RETURN head || num || tail;
END $$`,

	`CREATE FUNCTION @.ptb_fake_email(v text, k bytea, loc text, domain text, n int) RETURNS text
LANGUAGE sql IMMUTABLE AS
$$ SELECT CASE WHEN loc = 'NL' THEN
    @.ptb_pick({FIRSTMAIL}, k, 'mail_f', v) || '.' || @.ptb_pick({LASTMAIL}, k, 'mail_l', v) || '.' || @.ptb_hex(k, 'mail', v, n)
  WHEN loc IN ('DE', 'UK'{C_CODES}) THEN
    @.ptb_pick(CASE loc WHEN 'DE' THEN {FIRSTMAIL_DE}{C_FIRSTMAIL} ELSE {FIRSTMAIL_UK} END, k, 'mail_f', v) || '.' ||
    @.ptb_pick(CASE loc WHEN 'DE' THEN {LASTMAIL_DE}{C_LASTMAIL} ELSE {LASTMAIL_UK} END, k, 'mail_l', v) || '.' || @.ptb_hex(k, 'mail', v, n)
  ELSE 'user_' || @.ptb_hex(k, 'mail', v, n) END || '@' || domain $$`,

	// mobile numbers: NL 06-12345678, DE 0171 2345678, UK 07123 456789
	// (international form when the original starts with +)
	`CREATE FUNCTION @.ptb_fake_phone(v text, k bytea, loc text) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE u bigint := @.ptb_u(k, 'phone', v); n text := lpad((u % 100000000)::text, 8, '0');
BEGIN
  IF loc = 'NL' THEN
    IF v LIKE '+%' THEN
      RETURN '+31 6 ' || n;
    END IF;
    RETURN '06-' || n;
  ELSIF loc = 'DE' THEN
    n := (5 + (u / 100000000) % 3)::text || substr(n, 1, 1) || ' ' || substr(n, 2, 7);
    IF v LIKE '+%' THEN
      RETURN '+49 1' || n;
    END IF;
    RETURN '01' || n;
  ELSIF loc = 'UK' THEN
    n := lpad((u % 1000000000)::text, 9, '0');
    IF v LIKE '+%' THEN
      RETURN '+44 7' || substr(n, 1, 3) || ' ' || substr(n, 4, 6);
    END IF;
    RETURN '07' || substr(n, 1, 3) || ' ' || substr(n, 4, 6);{C_PHONE}
  END IF;
  RETURN '555-' || lpad((u % 10000000)::text, 7, '0');
END $$`,

	`CREATE FUNCTION @.ptb_fake_street(v text, k bytea, loc text) RETURNS text
LANGUAGE sql IMMUTABLE AS
$$ SELECT CASE loc WHEN 'NL' THEN @.ptb_pick({STREET}, k, 'street', v)
  WHEN 'DE' THEN @.ptb_pick({STREET_DE}, k, 'street', v)
  WHEN 'UK' THEN @.ptb_pick({STREET_UK}, k, 'street', v){C_STREET} ELSE 'street_' || @.ptb_hex(k, 'street', v, 6) END $$`,

	`CREATE FUNCTION @.ptb_fake_house_number(v text, k bytea, loc text) RETURNS text
LANGUAGE sql IMMUTABLE AS
$$ SELECT {C_HOUSE}(1 + @.ptb_u(k, 'house', v) % 250)::text{C_HOUSE_END} $$`,

	// NL postcode 1234 AB (no space if the original has none); letters as used by PostNL.
	// DE 5 digits, UK SW1A 1AA style (no space if the original is written without).
	`CREATE FUNCTION @.ptb_fake_postcode(v text, k bytea, loc text) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE u bigint := @.ptb_u(k, 'postcode', v); areas text[] := {UKAREAS}; out text;
BEGIN
  IF loc = 'DE' THEN
    RETURN lpad((1067 + u % 98931)::text, 5, '0');
  ELSIF loc = 'UK' THEN
    out := areas[1 + (u % cardinality(areas))::int] || (1 + (u / 20) % 20)::text;
    IF NOT v ~ '^[A-Za-z0-9]{5,7}$' THEN
      out := out || ' ';
    END IF;
    RETURN out || ((u / 400) % 10)::text || substr('ABDEFGHJLNPQRSTUWXYZ', 1 + ((u / 4000) % 20)::int, 1) ||
      substr('ABDEFGHJLNPQRSTUWXYZ', 1 + ((u / 80000) % 20)::int, 1);{C_POSTCODE}
  END IF;
  IF loc <> 'NL' THEN
    RETURN lpad((u % 100000)::text, 5, '0');
  END IF;
  RETURN (1000 + u % 9000)::text || CASE WHEN v LIKE '% %' THEN ' ' ELSE '' END ||
    substr('ABCEGHJKLMNPRSTVWXZ', 1 + ((u / 9000) % 19)::int, 1) || substr('ABCEGHJKLMNPRSTVWXZ', 1 + ((u / 171000) % 19)::int, 1);
END $$`,

	`CREATE FUNCTION @.ptb_fake_city(v text, k bytea, loc text) RETURNS text
LANGUAGE sql IMMUTABLE AS
$$ SELECT CASE loc WHEN 'NL' THEN @.ptb_pick({CITY}, k, 'city', v)
  WHEN 'DE' THEN @.ptb_pick({CITY_DE}, k, 'city', v)
  WHEN 'UK' THEN @.ptb_pick({CITY_UK}, k, 'city', v){C_CITY} ELSE 'city_' || @.ptb_hex(k, 'city', v, 6) END $$`,

	// NL/DE: Street 12, 1234 AB City; UK: 12 Street, City SW1A 1AA; locale files: their address
	`CREATE FUNCTION @.ptb_fake_address(v text, k bytea, loc text) RETURNS text
LANGUAGE sql IMMUTABLE AS
$$ SELECT CASE WHEN loc = 'UK' THEN
    @.ptb_fake_house_number(v, k, loc) || ' ' || @.ptb_fake_street(v, k, loc) || ', ' ||
    @.ptb_fake_city(v, k, loc) || ' ' || @.ptb_fake_postcode(v || ' ', k, loc){C_ADDRESS}
  ELSE @.ptb_fake_street(v, k, loc) || ' ' || @.ptb_fake_house_number(v, k, loc) || ', ' ||
    @.ptb_fake_postcode(v || ' ', k, loc) || ' ' || @.ptb_fake_city(v, k, loc) END $$`,

	// valid IBAN (mod-97) of the country of the original (NL, DE, GB or of a
	// locale file), else of the locale; grouped by 4 when the original has spaces
	`CREATE FUNCTION @.ptb_fake_iban(v text, k bytea, loc text) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE
  u bigint := @.ptb_u(k, 'iban', v);
  banks text[] := {BANKS};
  b int := 1 + (u % cardinality(banks))::int;
  acct text := lpad(((u / 8) % 10000000000)::text, 10, '0');
  nums text[] := {BANKNUMS};
  cc text := upper(left(replace(v, ' ', ''), 2));
  bban text;
  r text;
BEGIN
  IF cc NOT IN ('NL', 'DE', 'GB'{C_IBANCC}) THEN
    cc := CASE loc WHEN 'DE' THEN 'DE' WHEN 'UK' THEN 'GB'{C_IBANLOC} ELSE 'NL' END;
  END IF;
  IF cc = 'DE' THEN
    bban := ({DEBANKS})[1 + (u % cardinality({DEBANKS}))::int] || acct; -- Bankleitzahl (8) + account (10)
  ELSIF cc = 'GB' THEN
    -- bank (4 letters) + sort code (6) + account (8)
    bban := ({UKBANKS})[1 + (u % cardinality({UKBANKS}))::int] || lpad(((u / 8) % 1000000)::text, 6, '0') || lpad(((u / 8000000) % 100000000)::text, 8, '0');{C_IBAN}
  END IF;
  IF cc = 'NL' THEN
    r := 'NL' || lpad((98 - ((nums[b] || acct || '232100')::numeric % 97))::text, 2, '0') || banks[b] || acct;
  ELSE
    r := cc || lpad(@.ptb_iban_check(cc, bban)::text, 2, '0') || bban;
  END IF;
  IF v LIKE '% %' THEN
    r := rtrim(regexp_replace(r, '(.{4})', '\1 ', 'g'));
  END IF;
  RETURN r;
END $$`,

	// valid BSN (11-check)
	`CREATE FUNCTION @.ptb_fake_bsn(v text, k bytea, loc text) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE
  d text := (10000000 + @.ptb_u(k, 'bsn', v) % 90000000)::text;
  s int;
BEGIN
  FOR round IN 1..2 LOOP
    s := 0;
    FOR i IN 1..8 LOOP
      s := s + substr(d, i, 1)::int * (10 - i);
    END LOOP;
    EXIT WHEN s % 11 < 10;
    -- check digit 10 is invalid: change the last digit (the sum changes by 2 or -18)
    d := left(d, 7) || ((right(d, 1)::int + 1) % 10)::text;
  END LOOP;
  RETURN d || (s % 11)::text;
END $$`,

	// check of a Belgian national register number (for key_map on existing
	// values): 97 - (number mod 97), with a 2 in front for people born from 2000
	`CREATE FUNCTION @.ptb_rrn_check(p text, y2000 boolean) RETURNS int
LANGUAGE sql IMMUTABLE AS
$$ SELECT 97 - ((CASE WHEN y2000 THEN 2000000000 ELSE 0 END + p::bigint) % 97)::int $$`,

	// German tax ID (Steuer-Identifikationsnummer): 11 digits, the first not 0;
	// in the first 10 one digit occurs twice and one not at all; check digit
	// ISO 7064 MOD 11,10.
	`CREATE FUNCTION @.ptb_steuer_check(p text) RETURNS int
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE prod int := 10; sm int;
BEGIN
  FOR i IN 1..10 LOOP
    sm := (substr(p, i, 1)::int + prod) % 10;
    IF sm = 0 THEN
      sm := 10;
    END IF;
    prod := (sm * 2) % 11;
  END LOOP;
  RETURN CASE WHEN 11 - prod = 10 THEN 0 ELSE 11 - prod END;
END $$`,

	`CREATE FUNCTION @.ptb_fake_steuer_id(v text, k bytea) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE
  d text[] := ARRAY['0','1','2','3','4','5','6','7','8','9'];
  t text; j int; p text; pos int; dup text;
BEGIN
  -- keyed shuffle of the 10 digits; the first 9 are used, one of them twice
  FOR i IN REVERSE 10..2 LOOP
    j := 1 + (@.ptb_u(k, 'steuer' || i, v) % i)::int;
    t := d[i]; d[i] := d[j]; d[j] := t;
  END LOOP;
  IF d[1] = '0' THEN
    t := d[1]; d[1] := d[2]; d[2] := t;
  END IF;
  p := array_to_string(d[1:9], '');
  dup := d[1 + (@.ptb_u(k, 'steuer_dup', v) % 9)::int];
  pos := 2 + (@.ptb_u(k, 'steuer_pos', v) % 9)::int;
  p := left(p, pos - 1) || dup || substr(p, pos);
  RETURN p || @.ptb_steuer_check(p);
END $$`,

	// UK National Insurance number: AB 12 34 56 C (spaces when the original has them);
	// no D, F, I, Q, U, V; no O as second letter; not BG, GB, NK, KN, TN, NT, ZZ.
	`CREATE FUNCTION @.ptb_fake_nino(v text, k bytea) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE
  u bigint := @.ptb_u(k, 'nino', v);
  a text := substr('ABCEGHJKLMNOPRSTWXYZ', 1 + (u % 20)::int, 1);
  b text := substr('ABCEGHJKLMNPRSTWXYZ', 1 + ((u / 20) % 19)::int, 1);
  n text := lpad(((u / 380) % 1000000)::text, 6, '0');
  c text := substr('ABCD', 1 + ((u / 380000000) % 4)::int, 1);
BEGIN
  IF a || b IN ('BG', 'GB', 'NK', 'KN', 'TN', 'NT', 'ZZ') THEN
    b := 'A';
  END IF;
  IF v LIKE '% %' THEN
    RETURN a || b || ' ' || substr(n, 1, 2) || ' ' || substr(n, 3, 2) || ' ' || substr(n, 5, 2) || ' ' || c;
  END IF;
  RETURN a || b || n || c;
END $$`,

	// national ID of the locale: BSN (NL and neutral), Steuer-ID (DE), National
	// Insurance number (UK), the pattern of a locale file
	`CREATE FUNCTION @.ptb_fake_national_id(v text, k bytea, loc text) RETURNS text
LANGUAGE sql IMMUTABLE AS
$$ SELECT CASE loc WHEN 'DE' THEN @.ptb_fake_steuer_id(v, k)
  WHEN 'UK' THEN @.ptb_fake_nino(v, k){C_NATID} ELSE @.ptb_fake_bsn(v, k, loc) END $$`,

	// documentation ranges only (RFC 5737 / RFC 3849)
	`CREATE FUNCTION @.ptb_fake_ip(v text, k bytea, loc text) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE u bigint := @.ptb_u(k, 'ip', v);
BEGIN
  IF v LIKE '%:%' THEN
    RETURN '2001:db8::' || to_hex((u % 65536)::int) || ':' || to_hex(((u / 65536) % 65536)::int);
  END IF;
  RETURN (ARRAY['192.0.2.','198.51.100.','203.0.113.'])[1 + (u % 3)::int] || (1 + (u / 3) % 254)::text;
END $$`,

	// Type4Type: every character is replaced by a random one of the same type:
	// a digit by a digit, a capital by a capital, a small letter by a small letter
	// (letters with accents too, by a plain a-z / A-Z); anything else stays, so
	// the length and the layout stay. Random per value from the Build key: the
	// same value gives the same result within a Build. num (number columns): only
	// digits change, a leading non-zero digit of a longer number stays non-zero
	// (same number of digits), a 0 before the point stays 0, an exponent stays,
	// and the result stays within bound (integer types).
	`CREATE FUNCTION @.ptb_type4type(v text, k bytea, num boolean, bound numeric) RETURNS text
LANGUAGE plpgsql IMMUTABLE AS
$$ DECLARE
  cs text[];
  len int;
  h bytea;
  j int := 0; -- replaced characters so far
  blk int := 0; -- block of 16 random numbers in h
  r int; o int; c text;
  first boolean := true; lead int := 0;
  res text;
BEGIN
  IF v IS NULL OR v = '' THEN
    RETURN v;
  END IF;
  cs := string_to_array(v, NULL);
  len := array_length(cs, 1);
  h := sha256(k || convert_to('type4type:' || v, 'UTF8'));
  FOR i IN 1..len LOOP
    c := cs[i];
    o := ascii(c);
    IF j / 16 > blk THEN
      h := sha256(h || k); -- the next 16 random numbers
      blk := j / 16;
    END IF;
    IF num AND (o = 69 OR o = 101) THEN
      EXIT; -- numbers: the exponent (1.5e+20) stays, so the value stays in range
    END IF;
    IF num AND first AND o = 48 THEN
      first := false; -- numbers: 0.53 keeps its 0 (it fits numeric(2,2))
    ELSIF o BETWEEN 48 AND 57 THEN
      r := get_byte(h, 2 * (j % 16)) * 256 + get_byte(h, 2 * (j % 16) + 1);
      IF num AND first AND o <> 48 AND i < len AND ascii(cs[i + 1]) BETWEEN 48 AND 57 THEN
        cs[i] := chr(49 + r % 9); -- 1-9: the number keeps its number of digits
        lead := i;
      ELSE
        cs[i] := chr(48 + r % 10);
      END IF;
      first := false;
      j := j + 1;
    ELSIF num THEN
      CONTINUE; -- numbers: only the digits change (sign, point, exponent stay)
    ELSIF o BETWEEN 65 AND 90 THEN
      r := get_byte(h, 2 * (j % 16)) * 256 + get_byte(h, 2 * (j % 16) + 1);
      cs[i] := chr(65 + r % 26);
      j := j + 1;
    ELSIF o BETWEEN 97 AND 122 THEN
      r := get_byte(h, 2 * (j % 16)) * 256 + get_byte(h, 2 * (j % 16) + 1);
      cs[i] := chr(97 + r % 26);
      j := j + 1;
    ELSIF o > 127 AND (c ~ '[[:alpha:]]' OR (o BETWEEN 192 AND 591 AND o NOT IN (215, 247))) THEN
      -- a letter with an accent (or another script): a plain letter of the same case
      r := get_byte(h, 2 * (j % 16)) * 256 + get_byte(h, 2 * (j % 16) + 1);
      IF c <> lower(c) OR o BETWEEN 192 AND 222 THEN
        cs[i] := chr(65 + r % 26);
      ELSE
        cs[i] := chr(97 + r % 26);
      END IF;
      j := j + 1;
    END IF;
  END LOOP;
  res := array_to_string(cs, '');
  IF num AND bound IS NOT NULL AND lead > 0 AND res ~ '^-?[0-9]+$' AND abs(res::numeric) > bound THEN
    -- too large for the integer type: a smaller first digit (below the first digit of the maximum)
    cs[lead] := chr(49 + get_byte(h, 0) % greatest(left(bound::text, 1)::int - 1, 1));
    res := array_to_string(cs, '');
  END IF;
  RETURN res;
END $$`,

	// letters and digits (a-z, A-Z, 0-9) replaced, except the first / last ones;
	// separators stay: 4111 1111 1111 1234 -> **** **** **** 1234
	`CREATE FUNCTION @.ptb_partial(v text, keep_first int, keep_last int, ch text) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE p text := ''; s text := '';
BEGIN
  IF keep_first > 0 THEN
    p := coalesce(substring(v FROM '^(?:[^[:alnum:]]*[[:alnum:]]){' || keep_first || '}'), v);
  END IF;
  IF keep_last > 0 THEN
    s := coalesce(substring(v FROM '(?:[[:alnum:]][^[:alnum:]]*){' || keep_last || '}$'), v);
  END IF;
  IF length(p) + length(s) >= length(v) THEN
    RETURN v;
  END IF;
  RETURN p || translate(substr(v, length(p) + 1, length(v) - length(p) - length(s)),
    '0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz', repeat(left(ch, 1), 62)) || s;
END $$`,

	// number ± pct %, the same change for the same value
	`CREATE FUNCTION @.ptb_noise(v numeric, k bytea, pct numeric, scale int) RETURNS numeric
LANGUAGE sql IMMUTABLE AS
$$ SELECT round(v * (1 + pct / 100 * ((@.ptb_u(k, 'noise', v::text) % 2000001)::numeric / 1000000 - 1)), scale) $$`,

	// 1..days days earlier or later, the same shift for the same value
	`CREATE FUNCTION @.ptb_shift_days(k bytea, v text, days int) RETURNS int
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE u bigint := @.ptb_u(k, 'shift', v);
BEGIN
  RETURN ((1 + u % days) * CASE WHEN (u / days) % 2 = 0 THEN 1 ELSE -1 END)::int;
END $$`,

	// ---------------------------------------------------------------- key methods (M3)

	// Keyed permutation of [0, n): an alternating Feistel network on [0, a) x [0, b)
	// (a*b >= n, a ~ b ~ sqrt(n)), 6 rounds of sha256 with the Build key, plus cycle
	// walking back into [0, n). One-to-one by construction.
	`CREATE FUNCTION @.ptb_perm(k bytea, salt text, x numeric, n numeric) RETURNS numeric
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE
  a numeric; b numeric; l numeric; r numeric; f numeric; h bytea; m numeric;
  ai bigint; bi bigint; li bigint; ri bigint; xi bigint; fi bigint;
  walks int := 0;
BEGIN
  IF n <= 1 THEN
    RETURN x;
  END IF;
  a := ceil(sqrt(n));
  b := ceil(n / a);
  IF a * b < 4611686018427387904 THEN
    -- fast path: everything fits in bigint
    ai := a; bi := b; xi := x;
    LOOP
      li := xi / bi;
      ri := xi - li * bi;
      FOR i IN 0..5 LOOP
        IF i % 2 = 0 THEN
          h := sha256(k || convert_to(salt || ':' || i || ':' || ri, 'UTF8'));
        ELSE
          h := sha256(k || convert_to(salt || ':' || i || ':' || li, 'UTF8'));
        END IF;
        fi := (get_byte(h, 0)::bigint << 48) | (get_byte(h, 1)::bigint << 40) | (get_byte(h, 2)::bigint << 32) |
          (get_byte(h, 3)::bigint << 24) | (get_byte(h, 4)::bigint << 16) | (get_byte(h, 5)::bigint << 8) | get_byte(h, 6);
        IF i % 2 = 0 THEN
          li := (li + fi % ai) % ai;
        ELSE
          ri := (ri + fi % bi) % bi;
        END IF;
      END LOOP;
      xi := li * bi + ri;
      EXIT WHEN xi < n;
      walks := walks + 1;
      IF walks > 100000 THEN
        RAISE EXCEPTION 'ptb_perm: no result';
      END IF;
    END LOOP;
    RETURN xi;
  END IF;
  LOOP
    l := div(x, b);
    r := x - l * b;
    FOR i IN 0..5 LOOP
      IF i % 2 = 0 THEN
        h := sha256(k || convert_to(salt || ':' || i || ':' || r::text, 'UTF8')); m := a;
      ELSE
        h := sha256(k || convert_to(salt || ':' || i || ':' || l::text, 'UTF8')); m := b;
      END IF;
      f := ((get_byte(h, 0)::bigint << 48) | (get_byte(h, 1)::bigint << 40) | (get_byte(h, 2)::bigint << 32) |
        (get_byte(h, 3)::bigint << 24) | (get_byte(h, 4)::bigint << 16) | (get_byte(h, 5)::bigint << 8) | get_byte(h, 6))::numeric;
      IF m > 72057594037927936 THEN
        f := f * 72057594037927936 + ((get_byte(h, 7)::bigint << 48) | (get_byte(h, 8)::bigint << 40) | (get_byte(h, 9)::bigint << 32) |
          (get_byte(h, 10)::bigint << 24) | (get_byte(h, 11)::bigint << 16) | (get_byte(h, 12)::bigint << 8) | get_byte(h, 13));
      END IF;
      IF i % 2 = 0 THEN
        l := mod(l + f, a);
      ELSE
        r := mod(r + f, b);
      END IF;
    END LOOP;
    x := l * b + r;
    EXIT WHEN x < n;
    walks := walks + 1;
    IF walks > 100000 THEN
      RAISE EXCEPTION 'ptb_perm: no result';
    END IF;
  END LOOP;
  RETURN x;
END $$`,

	// Format-preserving one-to-one map: digits stay digits, A-Z stay A-Z, a-z stay
	// a-z, every other character stays where it is (so the length stays the same).
	// num: a leading non-zero digit stays non-zero (numbers keep their length).
	`CREATE FUNCTION @.ptb_fpe(v text, k bytea, salt text, num boolean) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE
  cs text[] := string_to_array(v, NULL);
  len int := coalesce(array_length(cs, 1), 0);
  cls int[] := array_fill(0, ARRAY[greatest(len, 1)]); -- 0 fixed, 1 digit, 2 leading non-zero digit, 3 A-Z, 4 a-z
  shape text := '';
  xi bigint := 0; ni bigint := 1; x numeric; n numeric; big boolean := false;
  o int; nx int; t int; rad int; d int;
  first boolean := true;
BEGIN
  IF len = 0 THEN
    RETURN v;
  END IF;
  FOR i IN 1..len LOOP
    o := ascii(cs[i]); t := 0;
    IF o BETWEEN 48 AND 57 THEN
      nx := CASE WHEN i < len THEN ascii(cs[i + 1]) ELSE 0 END;
      IF num AND first AND o <> 48 AND nx BETWEEN 48 AND 57 THEN
        t := 2; rad := 9; d := o - 49;
      ELSE
        t := 1; rad := 10; d := o - 48;
      END IF;
      first := false;
    ELSIF o BETWEEN 65 AND 90 THEN
      t := 3; rad := 26; d := o - 65;
    ELSIF o BETWEEN 97 AND 122 THEN
      t := 4; rad := 26; d := o - 97;
    END IF;
    cls[i] := t;
    IF t = 0 THEN
      shape := shape || cs[i];
    ELSE
      shape := shape || chr(t);
      IF NOT big AND ni > 36028797018963968 THEN -- 2^55: continue in numeric
        big := true; x := xi; n := ni;
      END IF;
      IF big THEN
        x := x * rad + d; n := n * rad;
      ELSE
        xi := xi * rad + d; ni := ni * rad;
      END IF;
    END IF;
  END LOOP;
  IF NOT big THEN
    IF ni = 1 THEN
      RETURN v;
    END IF;
    xi := @.ptb_perm(k, salt || ':' || shape, xi, ni);
    FOR i IN REVERSE len..1 LOOP
      t := cls[i];
      CONTINUE WHEN t = 0;
      rad := CASE t WHEN 1 THEN 10 WHEN 2 THEN 9 ELSE 26 END;
      cs[i] := chr((xi % rad)::int + CASE t WHEN 1 THEN 48 WHEN 2 THEN 49 WHEN 3 THEN 65 ELSE 97 END);
      xi := xi / rad;
    END LOOP;
    RETURN array_to_string(cs, '');
  END IF;
  x := @.ptb_perm(k, salt || ':' || shape, x, n);
  FOR i IN REVERSE len..1 LOOP
    t := cls[i];
    CONTINUE WHEN t = 0;
    rad := CASE t WHEN 1 THEN 10 WHEN 2 THEN 9 ELSE 26 END;
    cs[i] := chr(mod(x, rad)::int + CASE t WHEN 1 THEN 48 WHEN 2 THEN 49 WHEN 3 THEN 65 ELSE 97 END);
    x := div(x, rad);
  END LOOP;
  RETURN array_to_string(cs, '');
END $$`,

	`CREATE FUNCTION @.ptb_bsn_check(p text) RETURNS int
LANGUAGE sql IMMUTABLE AS
$$ SELECT (substr(p, 1, 1)::int * 9 + substr(p, 2, 1)::int * 8 + substr(p, 3, 1)::int * 7 + substr(p, 4, 1)::int * 6 +
  substr(p, 5, 1)::int * 5 + substr(p, 6, 1)::int * 4 + substr(p, 7, 1)::int * 3 + substr(p, 8, 1)::int * 2) % 11 $$`,

	// BSN: a valid BSN maps to another valid BSN (a keyed permutation of the first
	// 8 digits, cycle walking until the check digit is valid); any other 9-digit
	// value maps to a 9-digit value that is not a valid BSN; other values: ptb_fpe.
	`CREATE FUNCTION @.ptb_key_bsn(v text, k bytea, num boolean) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE x numeric; p text; walks int := 0;
BEGIN
  IF v !~ '^[0-9]{9}$' THEN
    RETURN @.ptb_fpe(v, k, 'key_bsn', num);
  END IF;
  IF @.ptb_bsn_check(left(v, 8)) = substr(v, 9, 1)::int THEN
    x := left(v, 8)::numeric;
    LOOP
      x := @.ptb_perm(k, 'key_bsn8', x, 100000000);
      p := lpad(x::text, 8, '0');
      EXIT WHEN @.ptb_bsn_check(p) < 10 AND NOT (num AND p LIKE '0%');
      walks := walks + 1;
      IF walks > 100000 THEN
        RAISE EXCEPTION 'ptb_key_bsn: no result';
      END IF;
    END LOOP;
    RETURN p || @.ptb_bsn_check(p);
  END IF;
  x := v::numeric;
  LOOP
    x := @.ptb_perm(k, 'key_bsn9', x, 1000000000);
    p := lpad(x::text, 9, '0');
    EXIT WHEN @.ptb_bsn_check(left(p, 8)) <> substr(p, 9, 1)::int AND NOT (num AND p LIKE '0%');
    walks := walks + 1;
    IF walks > 100000 THEN
      RAISE EXCEPTION 'ptb_key_bsn: no result';
    END IF;
  END LOOP;
  RETURN p;
END $$`,

	// IBAN check digits for country cc and BBAN (2..98)
	`CREATE FUNCTION @.ptb_iban_check(cc text, bban text) RETURNS int
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE m int := 0; o int; s text := bban || cc || '00';
BEGIN
  FOR i IN 1..length(s) LOOP
    o := ascii(substr(s, i, 1));
    IF o BETWEEN 65 AND 90 THEN
      m := (m * 100 + o - 55) % 97;
    ELSE
      m := (m * 10 + o - 48) % 97;
    END IF;
  END LOOP;
  RETURN 98 - m;
END $$`,

	// IBAN: the country stays, the BBAN is mapped with ptb_fpe, the check digits
	// are recomputed (an invalid IBAN keeps its "error", so the map stays
	// one-to-one); spaces stay where they were. Other values: ptb_fpe.
	`CREATE FUNCTION @.ptb_key_iban(v text, k bytea, num boolean) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE
  s text := replace(v, ' ', '');
  cc text; chk int; bban text; nb text; r text; res text := ''; j int := 1;
BEGIN
  IF s !~ '^[A-Z]{2}[0-9]{2}[A-Z0-9]{1,30}$' THEN
    RETURN @.ptb_fpe(v, k, 'key_iban', num);
  END IF;
  cc := left(s, 2);
  chk := substr(s, 3, 2)::int;
  bban := substr(s, 5);
  nb := @.ptb_fpe(bban, k, 'key_iban:' || cc, false);
  -- Belgian account numbers carry their own check (last 2 digits): keep it valid
  IF cc = 'BE' AND bban ~ '^[0-9]{12}$' AND right(bban, 2)::int = coalesce(nullif(left(bban, 10)::bigint % 97, 0), 97) THEN
    nb := @.ptb_fpe(left(bban, 10), k, 'key_iban_be', false);
    nb := nb || lpad(coalesce(nullif(nb::bigint % 97, 0), 97)::text, 2, '0');
  END IF;
  r := cc || lpad(((@.ptb_iban_check(cc, nb) + chk - @.ptb_iban_check(cc, bban) + 200) % 100)::text, 2, '0') || nb;
  IF s = v THEN
    RETURN r;
  END IF;
  FOR i IN 1..length(v) LOOP
    IF substr(v, i, 1) = ' ' THEN
      res := res || ' ';
    ELSE
      res := res || substr(r, j, 1);
      j := j + 1;
    END IF;
  END LOOP;
  RETURN res;
END $$`,

	// the digits of v replaced in order by those of d; separators stay
	`CREATE FUNCTION @.ptb_put_digits(v text, d text) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE res text := ''; j int := 1; c text;
BEGIN
  FOR i IN 1..length(v) LOOP
    c := substr(v, i, 1);
    IF c BETWEEN '0' AND '9' THEN
      res := res || substr(d, j, 1);
      j := j + 1;
    ELSE
      res := res || c;
    END IF;
  END LOOP;
  RETURN res;
END $$`,

	// National IDs, one-to-one: a 9-digit value as BSN (ptb_key_bsn); a valid
	// Belgian national register number maps to a valid one (the first 9 digits
	// permuted, the check recomputed for the same century); a valid German tax
	// ID gets a valid check digit again; a valid UK National Insurance number maps
	// to a valid one (ptb_key_nino); separators stay. Other values: ptb_fpe.
	// An 11-digit number can pass both the Belgian and the German check: the
	// locale of the key group decides which one is tried first.
	`CREATE FUNCTION @.ptb_key_nid(v text, k bytea, num boolean, loc text) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE s text := regexp_replace(v, '[^0-9]', '', 'g'); p text; y2000 boolean; rrn boolean; stid boolean;
BEGIN
  IF v ~ '^[0-9]{9}$' THEN
    RETURN @.ptb_key_bsn(v, k, num);
  END IF;
  IF length(s) = 11 AND v ~ '^[0-9 .-]+$' THEN
    rrn := right(s, 2)::int IN (@.ptb_rrn_check(left(s, 9), false), @.ptb_rrn_check(left(s, 9), true));
    stid := left(s, 1) <> '0' AND right(s, 1)::int = @.ptb_steuer_check(left(s, 10));
    IF stid AND (loc = 'DE' OR NOT rrn) THEN
      p := @.ptb_fpe(left(s, 10), k, 'key_steuer', true);
      RETURN @.ptb_put_digits(v, p || @.ptb_steuer_check(p));
    END IF;
    IF rrn THEN
      y2000 := right(s, 2)::int <> @.ptb_rrn_check(left(s, 9), false);
      p := lpad(@.ptb_perm(k, 'key_rrn', left(s, 9)::numeric, 1000000000)::text, 9, '0');
      RETURN @.ptb_put_digits(v, p || lpad(@.ptb_rrn_check(p, y2000)::text, 2, '0'));
    END IF;
  END IF;
  IF upper(replace(v, ' ', '')) ~ '^[A-Z]{2}[0-9]{6}[A-D]$' THEN
    p := @.ptb_key_nino(upper(replace(v, ' ', '')), k);
    IF p IS NOT NULL THEN
      RETURN @.ptb_put_chars(v, p);
    END IF;
  END IF;
  RETURN @.ptb_fpe(v, k, 'key_nid', num);
END $$`,

	// UK National Insurance number, one-to-one over all valid numbers: prefix
	// (one of the allowed letter pairs), 6 digits and suffix A-D form one index
	// that is permuted. NULL for a value that is not a valid number.
	`CREATE FUNCTION @.ptb_key_nino(v text, k bytea) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE pre text[] := {NINOPREFIXES}; i int; x numeric; n numeric;
BEGIN
  i := array_position(pre, left(v, 2));
  IF i IS NULL THEN
    RETURN NULL;
  END IF;
  n := cardinality(pre)::numeric * 4000000;
  x := ((i - 1)::numeric * 1000000 + substr(v, 3, 6)::numeric) * 4 + (ascii(right(v, 1)) - 65);
  x := @.ptb_perm(k, 'key_nino', x, n);
  RETURN pre[1 + div(x, 4000000)::int] || lpad(mod(div(x, 4), 1000000)::text, 6, '0') || chr(65 + mod(x, 4)::int);
END $$`,

	// the characters of v other than spaces replaced in order by those of d
	`CREATE FUNCTION @.ptb_put_chars(v text, d text) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE res text := ''; j int := 1;
BEGIN
  FOR i IN 1..length(v) LOOP
    IF substr(v, i, 1) = ' ' THEN
      res := res || ' ';
    ELSE
      res := res || substr(d, j, 1);
      j := j + 1;
    END IF;
  END LOOP;
  RETURN res;
END $$`,

	// long keyed hash (n hex characters), optionally shaped as an email address
	`CREATE FUNCTION @.ptb_key_hash(v text, k bytea, n int, email boolean, domain text) RETURNS text
LANGUAGE sql IMMUTABLE AS
$$ SELECT CASE WHEN email THEN 'u_' || @.ptb_hex(k, 'key_hash', v, n) || '@' || domain
  ELSE @.ptb_hex(k, 'key_hash', v, n) END $$`,
}

// policyFingerprint identifies the policy content in the audit report.
func policyFingerprint(p *MaskPolicy) string {
	if p == nil {
		return "-"
	}
	b, _ := json.Marshal(p)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:6])
}

// ---------------------------------------------------------------- free text, JSON (M4)

// maskJSONSQL: scrub, lorem and the JSON functions (created after ptb_json_key).
var maskJSONSQL = []string{
	`CREATE FUNCTION @.ptb_matches(v text, pat text) RETURNS text[]
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE out text[] := '{}'; m text; i int := 1;
BEGIN
  -- all distinct matches, found without a query (regexp_substr, PostgreSQL 15+)
  LOOP
    m := regexp_substr(v, pat, 1, i);
    EXIT WHEN m IS NULL;
    IF NOT m = ANY (out) THEN
      out := out || m;
    END IF;
    i := i + 1;
  END LOOP;
  RETURN out;
END $$`,

	// Free text: personal data found by pattern is replaced by fake values, using
	// the same functions as for columns (so the same email gets the same fake
	// address in a column and in a text). Names without a pattern are not found.
	// Each pattern is first tested with a cheap boolean match.
	`CREATE FUNCTION @.ptb_scrub(v text, k bytea, loc text) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE r text := v; m text; pc text; rest text; ibans text[] := '{}';
  p_mail text := '[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}';
  p_iban text := '\m[A-Z]{2}[0-9]{2}(?: ?[A-Z0-9]{4}){2,7}(?: ?[A-Z0-9]{1,3})?\M';
  p_card text := '\m[0-9]{4}(?:[ -]?[0-9]{4}){3}\M';
  p_ip text := '\m(?:[0-9]{1,3}\.){3}[0-9]{1,3}\M';
  p_bsn text := '\m[0-9]{9}\M';
  p_phone text := '(?:\+31[ -]?(?:\(0\)[ -]?)?|\m0)[1-9](?:[ -]?[0-9]){8}\M';
  p_street text := '\m[A-Z][a-z]+(?:straat|weg|laan|plein|kade|gracht|dijk|singel|steeg|dreef|park|hof|pad|markt|plantsoen|baan|wal|veld) [0-9]{1,5}[a-zA-Z]?\M';
  p_pc text := '\m[1-9][0-9]{3} ?[A-Z]{2}\M(?: [A-Z][a-z]+(?:(?:[ -][a-z]+)+[ -][A-Z][a-z]+)?)?';
  -- DE, UK; +32 (Belgian) numbers are found too and get a number of the locale
  p_intl text := '\+(?:31|32|49|44)[ -]?(?:\(0\)[ -]?)?[1-9](?:[ ./-]?[0-9]){7,11}\M';
  -- (not right after a digit and . or -: no phone numbers inside IDs and dates)
  p_phone_de text := '(?<![0-9][.-])\m0[1-9][0-9]{1,4}(?:[ /-]?[0-9]){5,9}\M';
  p_phone_uk text := '(?<![0-9][.-])\m0[1-9][0-9]{2,4}[ -]?[0-9]{3}[ -]?[0-9]{3,4}\M';
  p_stid text := '\m[1-9][0-9]{10}\M';
  p_nino text := '\m[A-CEGHJ-PR-TW-Z][A-CEGHJ-NPR-TW-Z] ?[0-9]{2} ?[0-9]{2} ?[0-9]{2} ?[A-D]\M';
  p_street_de text := '\m[A-ZÄÖÜ][a-zäöüß]+(?:straße|strasse|weg|allee|platz|gasse|ring|damm|ufer) [0-9]{1,4}[a-z]?\M';
  p_street_uk text := '\m[0-9]{1,4}[a-z]? (?:[A-Z][a-z]+ ){1,3}(?:Street|Road|Lane|Avenue|Close|Drive|Way|Court|Place|Gardens|Crescent|Terrace|Grove|Hill|Square|Row|Green|Walk|Mews)\M';
  p_pc_de text := '\m[0-9]{5} [A-ZÄÖÜ][a-zäöüß]+';
  p_pc_uk text := '\m[A-Z]{1,2}[0-9][0-9A-Z]? [0-9][A-Z]{2}\M';
  pl text;
BEGIN
  IF r !~ '[0-9@]' THEN
    RETURN r;
  END IF;
  IF strpos(r, '@') > 0 AND r ~ p_mail THEN
    FOREACH m IN ARRAY @.ptb_matches(r, p_mail) LOOP
      r := replace(r, m, @.ptb_fake_email(m, k, loc, 'example.invalid', 6));
    END LOOP;
  END IF;
{C_SCRUB}  IF r !~ '[0-9]{2}' THEN
    RETURN r;
  END IF;
  IF r ~ p_iban THEN
    FOREACH m IN ARRAY @.ptb_matches(r, p_iban) LOOP
      r := replace(r, m, @.ptb_fake_iban(m, k, loc));
    END LOOP;
    -- the (masked) IBANs: card, BSN and phone patterns below skip what is
    -- part of one (DE89 3704 0044 0532 0130 00 holds a "card number")
    ibans := @.ptb_matches(r, p_iban);
  END IF;
  IF r ~ p_card THEN
    FOREACH m IN ARRAY @.ptb_matches(r, p_card) LOOP
      CONTINUE WHEN EXISTS (SELECT 1 FROM unnest(ibans) i WHERE strpos(i, m) > 0);
      r := replace(r, m, @.ptb_partial(m, 0, 4, '*'));
    END LOOP;
  END IF;
  IF r ~ p_ip THEN
    FOREACH m IN ARRAY @.ptb_matches(r, p_ip) LOOP
      r := replace(r, m, @.ptb_fake_ip(m, k, loc));
    END LOOP;
  END IF;
  IF r ~ p_bsn THEN
    FOREACH m IN ARRAY @.ptb_matches(r, p_bsn) LOOP
      CONTINUE WHEN EXISTS (SELECT 1 FROM unnest(ibans) i WHERE strpos(i, m) > 0);
      r := replace(r, m, @.ptb_fake_bsn(m, k, loc));
    END LOOP;
  END IF;
  IF loc IN ('DE', 'UK') THEN
    -- national IDs of the country, then phone numbers: international ones with
    -- their own country (+32: as the locale), local ones as the locale
    IF loc = 'DE' AND r ~ p_stid THEN
      FOREACH m IN ARRAY @.ptb_matches(r, p_stid) LOOP
        IF right(m, 1)::int = @.ptb_steuer_check(left(m, 10)) THEN
          r := replace(r, m, @.ptb_fake_steuer_id(m, k));
        END IF;
      END LOOP;
    END IF;
    IF r ~ p_intl THEN
      FOREACH m IN ARRAY @.ptb_matches(r, p_intl) LOOP
        CONTINUE WHEN EXISTS (SELECT 1 FROM unnest(ibans) i WHERE strpos(i, m) > 0);
        r := replace(r, m, @.ptb_fake_phone(m, k, CASE substr(m, 2, 2) WHEN '31' THEN 'NL' WHEN '49' THEN 'DE' WHEN '44' THEN 'UK' ELSE loc END));
      END LOOP;
    END IF;
    pl := CASE loc WHEN 'DE' THEN p_phone_de ELSE p_phone_uk END;
    IF r ~ pl THEN
      FOREACH m IN ARRAY @.ptb_matches(r, pl) LOOP
        CONTINUE WHEN EXISTS (SELECT 1 FROM unnest(ibans) i WHERE strpos(i, m) > 0);
        r := replace(r, m, @.ptb_fake_phone(m, k, loc));
      END LOOP;
    END IF;
    -- Dutch numbers (06-12345678, 030-1234567) are found in every locale and,
    -- like +31 numbers, get a Dutch number
    IF r ~ p_phone THEN
      FOREACH m IN ARRAY @.ptb_matches(r, p_phone) LOOP
        CONTINUE WHEN left(m, 1) = '+' OR EXISTS (SELECT 1 FROM unnest(ibans) i WHERE strpos(i, m) > 0); -- +31: done above
        r := replace(r, m, @.ptb_fake_phone(m, k, 'NL'));
      END LOOP;
    END IF;
  ELSIF r ~ p_phone THEN
    FOREACH m IN ARRAY @.ptb_matches(r, p_phone) LOOP
      CONTINUE WHEN EXISTS (SELECT 1 FROM unnest(ibans) i WHERE strpos(i, m) > 0);
      r := replace(r, m, @.ptb_fake_phone(m, k, loc));
    END LOOP;
  END IF;
  IF loc NOT IN ('DE', 'UK') AND r ~ p_street THEN
    FOREACH m IN ARRAY @.ptb_matches(r, p_street) LOOP
      r := replace(r, m, @.ptb_fake_street(m, k, loc) || ' ' || @.ptb_fake_house_number(m, k, loc));
    END LOOP;
  END IF;
  IF loc = 'DE' AND r ~ p_street_de THEN
    FOREACH m IN ARRAY @.ptb_matches(r, p_street_de) LOOP
      r := replace(r, m, @.ptb_fake_street(m, k, 'DE') || ' ' || @.ptb_fake_house_number(m, k, 'DE'));
    END LOOP;
  END IF;
  IF loc = 'UK' AND r ~ p_street_uk THEN
    FOREACH m IN ARRAY @.ptb_matches(r, p_street_uk) LOOP
      r := replace(r, m, @.ptb_fake_house_number(m, k, 'UK') || ' ' || @.ptb_fake_street(m, k, 'UK'));
    END LOOP;
  END IF;
  IF loc = 'DE' AND r ~ p_pc_de THEN
    FOREACH m IN ARRAY @.ptb_matches(r, p_pc_de) LOOP
      r := replace(r, m, @.ptb_fake_postcode(m, k, 'DE') || ' ' || @.ptb_fake_city(m, k, 'DE'));
    END LOOP;
  END IF;
  IF loc NOT IN ('DE', 'UK') AND r ~ p_pc THEN
    FOREACH m IN ARRAY @.ptb_matches(r, p_pc) LOOP
      pc := substring(m FROM '^[1-9][0-9]{3} ?[A-Z]{2}');
      rest := btrim(substr(m, length(pc) + 1));
      IF rest = '' THEN
        r := replace(r, m, @.ptb_fake_postcode(pc, k, loc));
      ELSE
        r := replace(r, m, @.ptb_fake_postcode(pc, k, loc) || ' ' || @.ptb_fake_city(rest, k, loc));
      END IF;
    END LOOP;
  END IF;
  -- in every locale: UK National Insurance numbers and postcodes, and (after the
  -- NL patterns) Belgian, German and UK phone numbers in international form
  IF r ~ p_nino THEN
    FOREACH m IN ARRAY @.ptb_matches(r, p_nino) LOOP
      r := replace(r, m, @.ptb_fake_nino(m, k));
    END LOOP;
  END IF;
  IF r ~ p_pc_uk THEN
    FOREACH m IN ARRAY @.ptb_matches(r, p_pc_uk) LOOP
      r := replace(r, m, @.ptb_fake_postcode(m, k, 'UK'));
    END LOOP;
  END IF;
  IF loc NOT IN ('DE', 'UK') AND r ~ '\+(?:32|49|44)' THEN
    FOREACH m IN ARRAY @.ptb_matches(r, replace(p_intl, '31|', '')) LOOP
      CONTINUE WHEN EXISTS (SELECT 1 FROM unnest(ibans) i WHERE strpos(i, m) > 0);
      r := replace(r, m, @.ptb_fake_phone(m, k, CASE substr(m, 2, 2) WHEN '49' THEN 'DE' WHEN '44' THEN 'UK' ELSE loc END));
    END LOOP;
  END IF;
  RETURN r;
END $$`,

	// filler text of about the same length
	`CREATE FUNCTION @.ptb_lorem(v text, k bytea) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE
  w text[] := ARRAY['lorem','ipsum','dolor','sit','amet','consectetur','adipiscing','elit','sed','do','eiusmod',
    'tempor','incididunt','ut','labore','et','dolore','magna','aliqua','enim','ad','minim','veniam','quis','nostrud',
    'exercitation','ullamco','laboris','nisi','aliquip','ex','ea','commodo','consequat','duis','aute','irure','in',
    'reprehenderit','voluptate','velit','esse','cillum','fugiat','nulla','pariatur'];
  n int := 46; i int; r text := '';
BEGIN
  IF length(v) = 0 THEN
    RETURN v;
  END IF;
  i := (@.ptb_u(k, 'lorem', v) % n)::int;
  WHILE length(r) < length(v) LOOP
    r := r || w[1 + i % n] || ' ';
    i := i + 1;
  END LOOP;
  r := rtrim(left(r, length(v)));
  RETURN upper(left(r, 1)) || substr(r, 2);
END $$`,

	// one string inside JSON with a method ('' = scrub)
	`CREATE FUNCTION @.ptb_json_str(s text, method text, k bytea, loc text) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ BEGIN
  RETURN CASE method
    WHEN 'fake_first_name' THEN @.ptb_fake_first_name(s, k, loc)
    WHEN 'fake_last_name' THEN @.ptb_fake_last_name(s, k, loc)
    WHEN 'fake_full_name' THEN @.ptb_fake_full_name(s, k, loc)
    WHEN 'fake_email' THEN @.ptb_fake_email(s, k, loc, 'example.invalid', 6)
    WHEN 'fake_phone' THEN @.ptb_fake_phone(s, k, loc)
    WHEN 'fake_street' THEN @.ptb_fake_street(s, k, loc)
    WHEN 'fake_house_number' THEN @.ptb_fake_house_number(s, k, loc)
    WHEN 'fake_postcode' THEN @.ptb_fake_postcode(s, k, loc)
    WHEN 'fake_city' THEN @.ptb_fake_city(s, k, loc)
    WHEN 'fake_address' THEN @.ptb_fake_address(s, k, loc)
    WHEN 'fake_company' THEN @.ptb_fake_company(s, k, loc)
    WHEN 'fake_iban' THEN @.ptb_fake_iban(s, k, loc)
    WHEN 'fake_bsn' THEN @.ptb_fake_bsn(s, k, loc)
    WHEN 'fake_national_id' THEN @.ptb_fake_national_id(s, k, loc)
    WHEN 'fake_ip' THEN @.ptb_fake_ip(s, k, loc)
    WHEN 'partial' THEN @.ptb_partial(s, 0, 4, '*')
    WHEN 'hash' THEN @.ptb_hex(k, 'hash', s, 32)
    WHEN 'lorem' THEN @.ptb_lorem(s, k)
    WHEN 'keep' THEN s
    WHEN 'not_sensitive' THEN s
    ELSE @.ptb_scrub(s, k, loc)
  END;
END $$`,

	// Every string in a JSON document: the method of its key (by the policy's
	// name detectors), else scrub. Numbers only change under such a key.
	`CREATE FUNCTION @.ptb_json_auto(j jsonb, k bytea, loc text, method text) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE r jsonb; t text;
BEGIN
  CASE jsonb_typeof(j)
  WHEN 'object' THEN
    SELECT coalesce(jsonb_object_agg(e.key, @.ptb_json_auto(e.value, k, loc, @.ptb_json_key(e.key))), '{}'::jsonb)
      INTO r FROM jsonb_each(j) e;
    RETURN r;
  WHEN 'array' THEN
    SELECT coalesce(jsonb_agg(@.ptb_json_auto(e.value, k, loc, method) ORDER BY e.o), '[]'::jsonb)
      INTO r FROM jsonb_array_elements(j) WITH ORDINALITY e(value, o);
    RETURN r;
  WHEN 'string' THEN
    IF method = 'null' THEN
      RETURN 'null'::jsonb;
    END IF;
    RETURN to_jsonb(@.ptb_json_str(j #>> '{}', method, k, loc));
  WHEN 'number' THEN
    IF method IN ('', 'keep', 'not_sensitive', 'scrub', 'lorem') THEN
      RETURN j;
    END IF;
    IF method = 'null' THEN
      RETURN 'null'::jsonb;
    END IF;
    t := @.ptb_json_str(j #>> '{}', method, k, loc);
    IF t ~ '^-?[0-9]+(\.[0-9]+)?$' THEN
      RETURN to_jsonb(t::numeric);
    END IF;
    RETURN to_jsonb(t);
  ELSE
    RETURN j;
  END CASE;
END $$`,

	// one path: a string or number gets the method; an object or array below the
	// path gets it on all of its strings
	// Allowlist (1.5.0): only the listed paths (and everything below them) are
	// kept; every other string becomes filler text, every other number NULL;
	// objects, arrays, booleans and NULLs keep their place. p is the path so far,
	// its keys joined with chr(31).
	`CREATE FUNCTION @.ptb_json_allow(j jsonb, keep text[], k bytea, p text) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE AS
$$ DECLARE r jsonb; s text := chr(31);
BEGIN
  IF j IS NULL THEN
    RETURN NULL;
  END IF;
  IF EXISTS (SELECT 1 FROM unnest(keep) x WHERE x = '' OR p = x OR left(p, length(x) + 1) = x || s) THEN
    RETURN j;
  END IF;
  CASE jsonb_typeof(j)
  WHEN 'object' THEN
    SELECT coalesce(jsonb_object_agg(e.key, @.ptb_json_allow(e.value, keep, k,
             CASE WHEN p = '' THEN e.key ELSE p || s || e.key END)), '{}'::jsonb)
      INTO r FROM jsonb_each(j) e;
    RETURN r;
  WHEN 'array' THEN
    SELECT coalesce(jsonb_agg(@.ptb_json_allow(e.value, keep, k, p) ORDER BY e.o), '[]'::jsonb)
      INTO r FROM jsonb_array_elements(j) WITH ORDINALITY e(value, o);
    RETURN r;
  WHEN 'string' THEN
    RETURN to_jsonb(@.ptb_lorem(j #>> '{}', k));
  WHEN 'number' THEN
    RETURN 'null'::jsonb;
  ELSE
    RETURN j;
  END CASE;
END $$`,

	`CREATE FUNCTION @.ptb_json_path(j jsonb, p text[], method text, k bytea, loc text) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE STRICT AS
$$ DECLARE x jsonb := j #> p; t text;
BEGIN
  IF x IS NULL OR jsonb_typeof(x) = 'null' THEN
    RETURN j;
  END IF;
  IF method = 'null' THEN
    RETURN jsonb_set(j, p, 'null'::jsonb);
  END IF;
  IF jsonb_typeof(x) IN ('object', 'array') THEN
    RETURN jsonb_set(j, p, @.ptb_json_auto(x, k, loc, method));
  END IF;
  t := @.ptb_json_str(j #>> p, method, k, loc);
  IF jsonb_typeof(x) = 'number' AND t ~ '^-?[0-9]+(\.[0-9]+)?$' THEN
    RETURN jsonb_set(j, p, to_jsonb(t::numeric)); -- a number stays a number
  END IF;
  RETURN jsonb_set(j, p, to_jsonb(t));
END $$`,
}
