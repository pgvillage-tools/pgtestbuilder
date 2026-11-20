package main

import "sort"

// Edge is one relationship the selection follows: a real FK or a virtual FK.
type Edge struct {
	Virtual    bool
	Name       string
	Child      string
	ChildCols  []string
	Parent     string
	ParentCols []string
	Required   bool   // every child row must have a parent
	Condition  string // virtual FKs only: which child rows the relationship applies to
	FK         *FK
	VFK        *VirtualFK
}

func (e *Edge) Self() bool { return e.Child == e.Parent }

// Graph holds the relationships of one schema as the user wants them followed:
// real FKs (except "do not follow" and FKs to other schemas) plus virtual FKs.
type Graph struct {
	Edges []*Edge
	Out   map[string][]*Edge // by child table
	In    map[string][]*Edge // by parent table
}

func BuildGraph(c *Catalog, p *Profile) *Graph {
	g := &Graph{Out: map[string][]*Edge{}, In: map[string][]*Edge{}}
	skip := map[string]bool{}
	if p != nil {
		for _, n := range p.DoNotFollow {
			skip[n] = true
		}
	}
	for _, f := range c.FKs {
		if !c.Internal(f) || c.Tables[f.Child] == nil || skip[f.Name] {
			continue
		}
		g.add(&Edge{Name: f.Name, Child: f.Child, ChildCols: f.ChildCols, Parent: f.Parent,
			ParentCols: f.ParentCols, Required: f.Required, FK: f})
	}
	if p != nil {
		for i := range p.VirtualFKs {
			v := &p.VirtualFKs[i]
			child, parent := c.Tables[v.Child], c.Tables[v.Parent]
			if child == nil || parent == nil {
				continue // reported by the validation
			}
			req := v.Condition == "" && len(v.ChildColumns) > 0
			for _, col := range v.ChildColumns {
				if cc := child.Column(col); cc == nil || !cc.NotNull {
					req = false
				}
			}
			g.add(&Edge{Virtual: true, Name: v.Name, Child: v.Child, ChildCols: v.ChildColumns,
				Parent: v.Parent, ParentCols: v.ParentColumns, Required: req, Condition: v.Condition, VFK: v})
		}
	}
	return g
}

func (g *Graph) add(e *Edge) {
	g.Edges = append(g.Edges, e)
	g.Out[e.Child] = append(g.Out[e.Child], e)
	g.In[e.Parent] = append(g.In[e.Parent], e)
}

// Referrers are the other tables with a relationship to t.
func (g *Graph) Referrers(t string) []string {
	return edgeNames(g.In[t], func(e *Edge) string { return e.Child })
}

// Parents are the other tables t has a relationship to.
func (g *Graph) Parents(t string) []string {
	return edgeNames(g.Out[t], func(e *Edge) string { return e.Parent })
}

func (g *Graph) HasSelf(t string) bool {
	for _, e := range g.Out[t] {
		if e.Self() {
			return true
		}
	}
	return false
}

func edgeNames(edges []*Edge, pick func(*Edge) string) []string {
	seen := map[string]bool{}
	var out []string
	for _, e := range edges {
		if n := pick(e); !e.Self() && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}
