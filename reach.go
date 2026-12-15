package main

// Reachability (1.4.2): which tables can get rows with the current classes,
// worked out from the relationships alone (no database), the way the selection
// walks them. The class suggestion depends only on the structure; this check
// depends on the driving tables and shows at once, before a Calculate, which
// Follow or Parent only tables will get no rows.

// Unreached returns the Follow and Parent only tables that no selected row can
// reach:
//   - rows start in the driving tables (and the Full tables: all rows);
//   - down: from a driving table or a table reached downward into its children
//     along the relationships the selection follows down (never from a Full
//     parent, never into Full, Driving, Parent only, Structure only or Ignore);
//   - up: from every table with rows to its parents (rows reached upward are not
//     followed down, but their own parents are).
//
// It returns nil when the selection cannot be planned (no driving table yet).
func Unreached(c *Catalog, g *Graph, choices map[string]*TableChoice) map[string]bool {
	x, err := NewSelector(c, g, &Profile{}, choices, 0, "pg_temp")
	if err != nil {
		return nil
	}
	down := map[string]bool{} // driving tables and the tables reached downward
	has := map[string]bool{}  // every table that gets rows
	for n, t := range x.Tables {
		switch t.Class {
		case ClassDriving:
			down[n], has[n] = true, true
		case ClassFull:
			has[n] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for _, e := range x.down {
			if down[e.Parent] && !down[e.Child] {
				down[e.Child], has[e.Child], changed = true, true, true
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for _, e := range x.up {
			if has[e.Child] && !has[e.Parent] && x.Tables[e.Parent] != nil {
				has[e.Parent], changed = true, true
			}
		}
	}
	out := map[string]bool{}
	for n, t := range x.Tables {
		if (t.Class == ClassFollow || t.Class == ClassParent) && !has[n] {
			out[n] = true
		}
	}
	return out
}
