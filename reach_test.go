package main

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Reachability on the Tables tab", func() {
	var c *Catalog

	BeforeEach(func() {
		c = shopCatalog()
	})

	unreached := func(g *Graph, classes map[string]Class) map[string]bool {
		ch := shopChoices(c, 10)
		for n, cl := range classes {
			ch[n] = &TableChoice{Class: cl}
		}
		return Unreached(c, g, ch)
	}

	It("flags the Follow tables no row of a driving table can reach", func() {
		Expect(unreached(BuildGraph(c, nil), nil)).To(Equal(map[string]bool{"audit_log": true, "customer_notes": true}))
	})

	It("counts a parent of a reached table as reached (products, through order_lines)", func() {
		Expect(unreached(BuildGraph(c, nil), nil)).NotTo(HaveKey("products"))
	})

	It("reaches a Parent only table upward, not downward", func() {
		Expect(unreached(BuildGraph(c, nil), map[string]Class{"addresses": ClassParent})).NotTo(HaveKey("addresses"))
	})

	It("loses what was only reached through a table that gets no rows", func() {
		got := unreached(BuildGraph(c, nil), map[string]Class{"orders": ClassIgnore})
		Expect(got).To(HaveKey("order_lines"))
		Expect(got).To(HaveKey("products")) // only reached as a parent of order_lines
	})

	It("follows virtual foreign keys too", func() {
		p := &Profile{VirtualFKs: []VirtualFK{{Name: "notes_vfk", Child: "customer_notes", ChildColumns: []string{"customer_id"},
			Parent: "customers", ParentColumns: []string{"id"}, Orphans: OrphansLeaveOut}}}
		Expect(unreached(BuildGraph(c, p), nil)).NotTo(HaveKey("customer_notes"))
	})

	It("does not flag tables that get no rows on purpose (Structure only, Ignore)", func() {
		got := unreached(BuildGraph(c, nil), map[string]Class{"audit_log": ClassStructure, "customer_notes": ClassIgnore})
		Expect(got).To(BeEmpty())
	})

	It("says nothing before a driving table is chosen", func() {
		Expect(Unreached(c, BuildGraph(c, nil), SuggestedChoices(c, Suggest(c, BuildGraph(c, nil))))).To(BeNil())
	})
})
