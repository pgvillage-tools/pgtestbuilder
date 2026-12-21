package main

// The release check (code review 2026-12, SEC-001, DATA-001, DATA-002): one check
// of the masking before a Build, the same for the window and the command line.
// The window shows its problems and asks for an explicit decision (fix first, or
// build anyway with a stated reason, recorded in the Log and the audit report);
// the command line stops, as nobody is there to give a reason. The DBA decides
// about columns in advance with Keep plus a reason, which is not a problem.
//
// Strict privacy mode (a setting of the masking policy, so of the organisation)
// adds: content detection must have run, no column may have changed since, every
// column of a copied table needs an explicit decision, and partial masking needs
// a reason too.

import (
	"fmt"
	"sort"
	"strings"
)

// Kinds of release problems.
const (
	RelUnmasked     = "unmasked"       // sensitive-looking, no rule
	RelNotApplied   = "not applied"    // a rule that cannot be applied
	RelKeepNoReason = "keep no reason" // Keep without a reason
	RelPolicy       = "policy"         // the policy changed since the profile was saved
	RelDetectNever  = "detect never"   // strict: Detect never ran
	RelDetectChange = "detect changed" // strict: columns added or changed since Detect
	RelDetectStale  = "detect stale"   // 1.5.1, strict: the last Detect did not record the columns (before 1.5.0)
	RelUnclassified = "unclassified"   // strict: a column without an explicit decision
	RelPartial      = "partial"        // strict: partial masking without a reason
)

// ReleaseProblem is one thing the release check found.
type ReleaseProblem struct {
	Kind   string
	Column string // "table.column", or "" for the profile as a whole
	Text   string
}

// ReleaseCheck is the outcome of the check.
type ReleaseCheck struct {
	Strict   bool
	Problems []ReleaseProblem
	Warnings []string
}

// OK: nothing to decide.
func (rc ReleaseCheck) OK() bool { return len(rc.Problems) == 0 }

// HasKind tells whether a problem of a kind was found.
func (rc ReleaseCheck) HasKind(kind string) bool {
	for _, p := range rc.Problems {
		if p.Kind == kind {
			return true
		}
	}
	return false
}

var relOrder = []string{RelPolicy, RelUnmasked, RelNotApplied, RelKeepNoReason, RelDetectNever, RelDetectStale, RelDetectChange, RelPartial, RelUnclassified}

var relTitle = map[string]string{
	RelUnmasked:     "sensitive-looking column(s) without a rule",
	RelNotApplied:   "rule(s) that cannot be applied",
	RelKeepNoReason: "column(s) on Keep without a reason",
	RelPolicy:       "masking policy changed since the profile was saved",
	RelDetectNever:  "content detection never run (strict privacy mode)",
	RelDetectStale:  "Detect must run again: the last one did not record the columns (strict privacy mode)",
	RelDetectChange: "column(s) added or changed since the last Detect (strict privacy mode)",
	RelUnclassified: "column(s) without an explicit decision (strict privacy mode)",
	RelPartial:      "partially masked column(s) without a reason (strict privacy mode)",
}

// Summary is one line per kind, e.g. "2 sensitive-looking column(s) without a rule".
func (rc ReleaseCheck) Summary() []string {
	n := map[string]int{}
	for _, p := range rc.Problems {
		n[p.Kind]++
	}
	var out []string
	for _, k := range relOrder {
		switch {
		case n[k] == 0:
		case k == RelPolicy || k == RelDetectNever || k == RelDetectStale:
			out = append(out, relTitle[k])
		default:
			out = append(out, fmt.Sprintf("%d %s", n[k], relTitle[k]))
		}
	}
	return out
}

// Advice (1.5.1) is what the command line tells the DBA to do in the window.
func (rc ReleaseCheck) Advice() string {
	var parts []string
	if rc.HasKind(RelDetectNever) || rc.HasKind(RelDetectStale) || rc.HasKind(RelDetectChange) {
		parts = append(parts, "run Detect in the window")
	}
	only := true // only Detect problems: nothing else to decide yet
	for _, p := range rc.Problems {
		if p.Kind != RelDetectNever && p.Kind != RelDetectStale {
			only = false
		}
	}
	if !only {
		parts = append(parts, "decide about the columns (a method, Keep with a reason, or Not sensitive)")
	}
	return capFirst(strings.Join(parts, ", then ")) + " and save the profile"
}

// Lines lists the problems, most important kinds first, at most max per kind
// ("... and N more").
func (rc ReleaseCheck) Lines(max int) []string {
	by := map[string][]string{}
	for _, p := range rc.Problems {
		by[p.Kind] = append(by[p.Kind], p.Text)
	}
	var out []string
	for _, k := range relOrder {
		list := by[k]
		sort.Strings(list)
		for i, t := range list {
			if max > 0 && i == max {
				out = append(out, fmt.Sprintf("... and %d more %s", len(list)-max, relTitle[k]))
				break
			}
			out = append(out, t)
		}
	}
	return out
}

// Audit is the line of the audit report: "passed", or what was found and who
// built anyway, and why.
func (rc ReleaseCheck) Audit(by, reason string) string {
	mode := ""
	if rc.Strict {
		mode = " (strict privacy mode)"
	}
	if rc.OK() {
		return "passed" + mode
	}
	return fmt.Sprintf("%d problem(s)%s, built anyway by %s (%s): %s", len(rc.Problems), mode, dash(by), reason,
		strings.Join(rc.Lines(0), "; "))
}

// partialMasking tells whether a rule only masks part of a value: scrub replaces
// what matches a pattern, JSON without an allowlist only what it recognises.
func partialMasking(method string, o map[string]any) bool {
	switch method {
	case "scrub":
		return true
	case "json":
		_, allow := o["allow"]
		return !allow
	}
	return false
}

// partialNote explains a partially masked column (status and audit report).
func partialNote(method string) string {
	if method == "json" {
		return "partially masked: only recognised keys or the listed paths; other values are kept"
	}
	return "partially masked: pattern replacement only; names and other text are kept"
}

// releaseInput is what the check needs; copied tells which tables get rows.
type releaseInput struct {
	cat        *Catalog
	masker     *Masker
	prof       *Profile
	pol        *MaskPolicy
	copied     func(string) bool
	newProfile bool // the window: a profile started now (its rules are made with this policy)
}

// CheckRelease runs the release check.
func CheckRelease(in releaseInput) ReleaseCheck {
	rc := ReleaseCheck{Strict: in.pol != nil && in.pol.StrictPrivacy}
	reported := map[string]bool{} // columns with a problem already
	add := func(kind, col, text string) {
		rc.Problems = append(rc.Problems, ReleaseProblem{Kind: kind, Column: col, Text: text})
		if col != "" {
			reported[col] = true
		}
	}

	// the policy the rules were made with
	if in.pol != nil && in.prof != nil {
		now := policyFingerprint(in.pol)
		switch fp := in.prof.PolicyFingerprint; {
		case fp == now:
		case fp == "" && in.newProfile:
		case fp == "":
			add(RelPolicy, "", "the profile does not record which masking policy its rules were made with: "+
				"check the rules and save the profile")
		default:
			add(RelPolicy, "", fmt.Sprintf("the masking policy changed since the profile was saved (%s → %s): "+
				"review the changes and save the profile", fp, now))
		}
	}

	// the columns as the Build will mask them
	decided := map[string]bool{}
	if in.masker != nil {
		for _, c := range in.masker.Columns {
			decided[c.ID()] = c.Status != MaskNoRule && c.Status != ""
			switch {
			case c.Status == MaskNoRule:
				cat := c.Category
				if cat == "" {
					cat = "sensitive-looking"
				}
				add(RelUnmasked, c.ID(), fmt.Sprintf("%s (%s): no rule, copied unmasked", c.ID(), cat))
			case c.Status == MaskNotApplied:
				add(RelNotApplied, c.ID(), fmt.Sprintf("%s: %s", c.ID(), c.Note))
			case c.Status == MaskKept && strings.TrimSpace(c.Note) == "":
				add(RelKeepNoReason, c.ID(), fmt.Sprintf("%s: Keep without a reason", c.ID()))
			case rc.Strict && c.Partial && strings.TrimSpace(in.prof.ColumnRules[c.ID()].Reason) == "":
				add(RelPartial, c.ID(), fmt.Sprintf("%s: %s, no reason given", c.ID(), methodLabel(c.Method)))
			}
		}
	}

	// content detection
	if in.prof != nil && in.prof.DetectedAt == nil {
		if rc.Strict {
			add(RelDetectNever, "", "content detection (Detect) never ran for this source")
		} else {
			rc.Warnings = append(rc.Warnings, "Detect has never been run for this source; columns that are only recognisable by their content may be copied unmasked")
		}
	}
	if !rc.Strict || in.cat == nil || in.prof == nil {
		return rc
	}
	if in.prof.DetectedAt != nil {
		if in.prof.DetectedColumns == nil {
			add(RelDetectStale, "", "the last Detect was before 1.5.0 and did not record the columns: run Detect again")
		} else {
			for _, tn := range in.cat.Names {
				if !in.copied(tn) {
					continue
				}
				for _, c := range in.cat.Tables[tn].Columns {
					id := tn + "." + c.Name
					was, ok := in.prof.DetectedColumns[id]
					switch {
					case c.Generated != "":
					case !ok:
						add(RelDetectChange, id, id+": new since the last Detect")
					case was != c.Type:
						add(RelDetectChange, id, fmt.Sprintf("%s: type changed since the last Detect (%s → %s)", id, was, c.Type))
					}
				}
			}
		}
	}
	// every copied column needs an explicit decision
	for _, tn := range in.cat.Names {
		if !in.copied(tn) {
			continue
		}
		for _, c := range in.cat.Tables[tn].Columns {
			id := tn + "." + c.Name
			// one column, one problem: a column without a rule is reported as unmasked already
			if c.Generated != "" || decided[id] || reported[id] {
				continue
			}
			if _, ok := in.prof.ColumnRules[id]; ok {
				continue
			}
			add(RelUnclassified, id, id+": no decision (give it a method, Keep with a reason, or Not sensitive)")
		}
	}
	return rc
}

// methodLabel is the label of a method, or its name.
func methodLabel(name string) string {
	if m := methodByName(name); m != nil {
		return m.Label
	}
	return name
}
