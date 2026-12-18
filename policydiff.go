package main

import (
	"fmt"
	"sort"
	"strings"
)

// The parts of the policy change check without UI (see policychange.go).

// suggestMethod: see appUI.suggestedMethod.
func suggestMethod(cat *Catalog, pol *MaskPolicy, ci *ColInfo) (method string, cr CategoryRule, ok bool) {
	cr = pol.Categories[ci.Category]
	method = cr.Method
	if ci.Key {
		switch {
		case ci.Family == "text" && ci.Category == "email":
			method = "key_hash"
		case ci.Family == "text" || ci.Family == "number":
			method = "key_map"
		default:
			method = ""
		}
	} else if t := cat.Tables[ci.Table]; t != nil && t.IsUnique([]string{ci.Column}) && canCollide[method] &&
		!uniqueSafe(method, ci.Family) && (ci.Family == "text" || ci.Family == "number") {
		// A UNIQUE column with a method that can make two values equal would
		// make the Build fail: a one-to-one map keeps the values apart.
		method = "key_map"
	}
	for _, m := range MethodsFor(ci.Family, ci.Key, ci.NotNull) {
		if m.Name == method {
			return method, cr, true
		}
	}
	// the policy's catch-all (e.g. type4type), never on key columns
	if fb := pol.FallbackMethod; fb != "" && !ci.Key {
		if t := cat.Tables[ci.Table]; t != nil && t.IsUnique([]string{ci.Column}) && canCollide[fb] &&
			!uniqueSafe(fb, ci.Family) && (ci.Family == "text" || ci.Family == "number") {
			fb = "key_map"
		}
		for _, m := range MethodsFor(ci.Family, ci.Key, ci.NotNull) {
			if m.Name == fb {
				return fb, cr, true
			}
		}
	}
	return "", cr, false
}

// suggestRule is the rule Apply suggestions (and Update N rules) gives a
// sensitive-looking column; a fallback rule says why in its reason.
func suggestRule(cat *Catalog, pol *MaskPolicy, ci *ColInfo) (ColumnRule, bool) {
	method, cr, ok := suggestMethod(cat, pol, ci)
	if !ok {
		return ColumnRule{}, false
	}
	r := ColumnRule{Method: method}
	if method == cr.Method {
		r.Options = cr.Options
	} else if method == pol.FallbackMethod {
		why := "no method"
		if cr.Method != "" {
			why = cr.Method + " does not fit " + ci.Type
		}
		r.Reason = "fallback (" + ci.Category + ": " + why + ")"
	}
	return r, true
}

// PolicyChange is what changed for one column.
type PolicyChange struct {
	Column string
	Old    string // "category:method" from the profile ("" = not sensitive-looking then)
	New    string // "category:method" now ("" = not sensitive-looking now)
	Rule   string // current rule method ("" = none)
}

func policySuggestions(cat *Catalog, pol *MaskPolicy, cols map[string]*ColInfo) map[string]string {
	out := map[string]string{}
	for id, ci := range cols {
		if ci.Category == "" {
			continue
		}
		m, cr, ok := suggestMethod(cat, pol, ci)
		if !ok {
			m = "-"
		} else if m == cr.Method {
			m = ruleKey(ColumnRule{Method: m, Options: cr.Options})
		}
		out[id] = ci.Category + ":" + m
	}
	return out
}

// policyDiff compares the suggestions stored in the profile (oldFP, old) with
// the current ones. Without a stored fingerprint it compares the rules with the
// current suggestions instead.
func policyDiff(oldFP string, old, cur map[string]string, rules map[string]ColumnRule,
	exists, ignored func(string) bool) []PolicyChange {
	var changes []PolicyChange
	if oldFP == "" {
		// An older profile: compare the rules with the current suggestions
		// (a difference may be a deliberate choice).
		for id, s := range cur {
			if ignored(id) {
				continue
			}
			rule := ruleKey(rules[id])
			if m := methodOf(s); rule != m && rule != "keep" && rule != "not_sensitive" && m != "-" {
				changes = append(changes, PolicyChange{Column: id, New: s, Rule: rule})
			}
		}
	} else {
		ids := map[string]bool{}
		for id := range cur {
			ids[id] = true
		}
		for id := range old {
			if exists(id) {
				ids[id] = true
			}
		}
		for id := range ids {
			if ignored(id) {
				continue
			}
			if o, n := old[id], cur[id]; o != n {
				if n != "" && ruleKey(rules[id]) == methodOf(n) {
					continue // the rule already is the new suggestion
				}
				changes = append(changes, PolicyChange{Column: id, Old: o, New: n, Rule: ruleKey(rules[id])})
			}
		}
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Column < changes[j].Column })
	return changes
}

func tableOfColumn(id string) string {
	if i := strings.LastIndexByte(id, '.'); i > 0 {
		return id[:i]
	}
	return id
}

// ruleKey is the method as the policy change check compares it. JSON with an
// allowlist (1.5.0, full replacement) differs from JSON without one (partial
// masking), so the switch from one to the other shows up as a change.
func ruleKey(r ColumnRule) string {
	if r.Method == "json" {
		if _, ok := jsonAllowList(r.Options); ok {
			return "json+allow"
		}
	}
	return r.Method
}

// keyText shows a ruleKey in the window and the Log.
func keyText(k string) string {
	switch k {
	case "json+allow":
		return "json (allowlist)"
	case "json":
		return "json (all strings)"
	}
	return k
}

func methodOf(s string) string {
	_, m, _ := strings.Cut(s, ":")
	return m
}

func catOf(s string) string {
	c, _, _ := strings.Cut(s, ":")
	return c
}

// updatable: the rule still follows the old suggestion (or there is none),
// so it can follow the new one.
func (c PolicyChange) updatable() bool {
	if c.New == "" || methodOf(c.New) == "-" {
		return false
	}
	if c.Rule == "" {
		return true
	}
	return c.Old != "" && c.Rule == methodOf(c.Old) && c.Rule != methodOf(c.New)
}

func (c PolicyChange) text() string {
	rule := keyText(c.Rule)
	if rule == "" {
		rule = "no rule"
	}
	switch {
	case c.Old == "" && c.New != "" && c.Rule == "" && c.updatable():
		return fmt.Sprintf("%s: newly sensitive-looking (%s), suggested %s; no rule yet", c.Column, catOf(c.New), keyText(methodOf(c.New)))
	case c.Old == "" && c.New != "" && c.Rule == "":
		return fmt.Sprintf("%s: newly sensitive-looking (%s); no rule yet", c.Column, catOf(c.New))
	case c.Old == "" && c.New != "":
		return fmt.Sprintf("%s: suggested %s (%s), rule is %s", c.Column, keyText(methodOf(c.New)), catOf(c.New), rule)
	case c.New == "":
		return fmt.Sprintf("%s: no longer sensitive-looking (was %s), rule is %s", c.Column, catOf(c.Old), rule)
	}
	cat := catOf(c.New)
	if o := catOf(c.Old); o != cat {
		cat = o + " → " + cat // e.g. Detect found company names instead of person names
	}
	return fmt.Sprintf("%s: suggestion %s → %s (%s), rule is %s", c.Column, keyText(methodOf(c.Old)), keyText(methodOf(c.New)), cat, rule)
}
