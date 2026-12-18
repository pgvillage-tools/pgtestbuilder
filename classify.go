package main

import (
	"fmt"
	"math"
	"strings"
)

type Class string

const (
	ClassFull      Class = "full"
	ClassDriving   Class = "driving"
	ClassFollow    Class = "follow"
	ClassParent    Class = "parent"    // parent only: rows only as parents of selected rows, never as their children
	ClassStructure Class = "structure" // structure only: created in the target, without rows
	ClassIgnore    Class = "ignore"
)

var classOrder = []Class{ClassFull, ClassDriving, ClassFollow, ClassParent, ClassStructure, ClassIgnore}

// CopiesRows: the class copies rows (not Structure only or Ignore).
func (c Class) CopiesRows() bool { return c != ClassStructure && c != ClassIgnore }

// tableCopiesRows (1.5.0, BUG-004): the one rule for GUI and CLI. A table gets
// rows unless its class is Structure only or Ignore; a table without a choice
// counts as copied. Masking, the release check, bulk actions, policy changes and
// Detect all use it.
func tableCopiesRows(choices map[string]*TableChoice, table string) bool {
	ch := choices[table]
	return ch == nil || ch.Class.CopiesRows()
}

func (c Class) Label() string {
	switch c {
	case ClassFull:
		return "Full"
	case ClassDriving:
		return "Driving"
	case ClassIgnore:
		return "Ignore"
	case ClassParent:
		return "Parent only"
	case ClassStructure:
		return "Structure only"
	default:
		return "Follow"
	}
}

func classLabels() []string {
	out := make([]string, len(classOrder))
	for i, c := range classOrder {
		out[i] = c.Label()
	}
	return out
}

func classFromLabel(s string) Class {
	for _, c := range classOrder {
		if c.Label() == s {
			return c
		}
	}
	return ClassFollow
}

func validClass(c Class) bool {
	for _, x := range classOrder {
		if x == c {
			return true
		}
	}
	return false
}

// Suggestion is what the tool proposes for one table. The user decides.
type Suggestion struct {
	Class     Class
	Candidate bool // ★ possible driving table (marked, not pre-selected)
	Rank      int  // number of other tables that refer to it
	Reason    string
}

// Settings for the suggestion rules (see docs/design/overview.md, section 3).
const (
	smallMinRows  = 100  // a table is "small" with at most max(smallMinRows, ...
	smallFraction = 0.01 // ... smallFraction of the largest table) rows
	maxNamesShown = 3
)

// SmallLimit is the row count up to which a table counts as small.
func SmallLimit(c *Catalog) int64 {
	var largest int64
	for _, t := range c.Tables {
		if t.RowsKnown && t.Rows > largest {
			largest = t.Rows
		}
	}
	return max(int64(smallMinRows), int64(math.Round(smallFraction*float64(largest))))
}

// Suggest proposes a class for every table:
//
//  1. Full: small tables whose FKs point only to other Full tables (or no relationships).
//  2. ★ candidates (class Follow, marked): tables that other tables refer to and that have
//     at most one required FK to a non-Full table; and tables nothing can reach
//     (nobody refers to them and they only point to Full tables).
//  3. Follow: everything else.
//
// g holds the relationships (real FKs that are followed + virtual FKs).
func Suggest(c *Catalog, g *Graph) map[string]Suggestion {
	limit := SmallLimit(c)
	small := func(t *Table) bool { return t.RowsKnown && t.Rows <= limit }

	// 1. Full, repeated until stable (lookups that point to lookups).
	full := map[string]bool{}
	for changed := true; changed; {
		changed = false
		for _, n := range c.Names {
			t := c.Tables[n]
			if full[n] || !small(t) {
				continue
			}
			ok := true
			for _, p := range g.Parents(n) {
				if !full[p] {
					ok = false
					break
				}
			}
			if ok {
				full[n] = true
				changed = true
			}
		}
	}

	out := make(map[string]Suggestion, len(c.Tables))
	for _, n := range c.Names {
		t := c.Tables[n]
		refs := g.Referrers(n)
		s := Suggestion{Class: ClassFollow, Rank: len(refs)}
		rows := t.RowsText() + " rows"

		var nonFull, required []string // parents outside the lookups
		for _, p := range g.Parents(n) {
			if !full[p] {
				nonFull = append(nonFull, p)
			}
		}
		for _, e := range g.Out[n] {
			if !e.Self() && e.Required && !full[e.Parent] && !contains(required, e.Parent) {
				required = append(required, e.Parent)
			}
		}

		switch {
		case full[n]:
			s.Class = ClassFull
			switch {
			case len(refs) > 0:
				s.Reason = rows + ", " + referText(len(refs))
			case len(g.Out[n]) > 0:
				s.Reason = rows + ", only points to lookups"
			default:
				s.Reason = rows + ", no relationships"
			}
		case len(refs) == 0 && len(nonFull) == 0:
			// Nothing refers to it and it has no parents to be reached through.
			s.Candidate = true
			if len(g.Out[n]) == 0 && len(g.In[n]) == 0 {
				s.Reason = "★ " + rows + ", no relationships: only copied as Driving or Full"
			} else {
				s.Reason = "★ " + rows + ", nothing refers to it and it only points to lookups: only copied as Driving or Full"
			}
		case len(refs) > 0 && len(required) <= 1:
			s.Candidate = true
			parts := []string{"★ " + referText(len(refs))}
			if len(required) == 1 {
				parts = append(parts, "1 required parent ("+required[0]+")")
			} else {
				parts = append(parts, "no required parents outside the lookups")
			}
			s.Reason = strings.Join(parts, ", ")
		default:
			var parts []string
			if len(required) > 0 {
				parts = append(parts, "child of "+namesText(required))
			} else if len(nonFull) > 0 {
				parts = append(parts, "optional child of "+namesText(nonFull))
			}
			if len(refs) > 0 {
				parts = append(parts, referText(len(refs)))
			}
			s.Reason = strings.Join(parts, ", ")
		}
		if g.HasSelf(n) {
			s.Reason += " · self reference"
		}
		out[n] = s
	}
	return out
}

func referText(n int) string {
	if n == 1 {
		return "1 table refers to it"
	}
	return fmt.Sprintf("%d tables refer to it", n)
}

func namesText(names []string) string {
	if len(names) <= maxNamesShown {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:maxNamesShown], ", ") + fmt.Sprintf(" +%d", len(names)-maxNamesShown)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
