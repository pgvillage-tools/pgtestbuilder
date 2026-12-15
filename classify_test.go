package main

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Table classes", func() {
	var sugg map[string]Suggestion

	BeforeEach(func() {
		c := shopCatalog()
		sugg = Suggest(c, BuildGraph(c, nil))
	})

	Describe("the suggestion", func() {
		It("makes small lookup tables Full", func() {
			for _, n := range []string{"countries", "currencies", "app_settings", "employees", "categories"} {
				Expect(sugg[n].Class).To(Equal(ClassFull), n)
			}
			Expect(sugg["countries"].Reason).To(Equal("8 rows, 1 table refers to it"))
			Expect(sugg["app_settings"].Reason).To(Equal("5 rows, no relationships"))
		})

		It("counts a table as small up to max(100 rows, 1% of the largest table)", func() {
			Expect(SmallLimit(shopCatalog())).To(BeEquivalentTo(200)) // 1% of audit_log's 20,000
			c := newTestCatalog([]*Table{ttable("a", 5_000, nil), ttable("b", 150, nil)}, nil)
			Expect(SmallLimit(c)).To(BeEquivalentTo(100))
			Expect(Suggest(c, BuildGraph(c, nil))["b"].Class).To(Equal(ClassFollow))
		})

		It("marks driving candidates with at most one required parent outside the lookups", func() {
			Expect(sugg["customers"].Candidate).To(BeTrue())
			Expect(sugg["customers"].Reason).To(Equal("★ 2 tables refer to it, 1 required parent (addresses) · self reference"))
			Expect(sugg["addresses"].Candidate).To(BeTrue())
			Expect(sugg["addresses"].Reason).To(Equal("★ 2 tables refer to it, no required parents outside the lookups"))
			Expect(sugg["products"].Candidate).To(BeTrue())
		})

		It("does not pre-select a driving table: candidates stay Follow", func() {
			for n, s := range sugg {
				Expect(s.Class).NotTo(Equal(ClassDriving), n)
			}
		})

		It("marks large tables without relationships as candidates", func() {
			Expect(sugg["audit_log"].Candidate).To(BeTrue())
			Expect(sugg["audit_log"].Reason).To(ContainSubstring("only copied as Driving or Full"))
		})

		It("makes children with several required parents Follow", func() {
			Expect(sugg["orders"].Class).To(Equal(ClassFollow))
			Expect(sugg["orders"].Candidate).To(BeFalse())
			Expect(sugg["orders"].Reason).To(Equal("child of customers, addresses, 1 table refers to it"))
			Expect(sugg["order_lines"].Reason).To(Equal("child of orders, products"))
		})

		It("never suggests Parent only or Ignore", func() {
			for n, s := range sugg {
				Expect(s.Class).To(BeElementOf(ClassFull, ClassFollow), n)
			}
		})

		It("ranks a candidate by the number of tables that refer to it", func() {
			Expect(sugg["customers"].Rank).To(Equal(2))
			Expect(sugg["products"].Rank).To(Equal(1))
		})
	})

	Describe("labels", func() {
		It("has a label per class, in the order of the window", func() {
			Expect(classLabels()).To(Equal([]string{"Full", "Driving", "Follow", "Parent only", "Structure only", "Ignore"}))
		})

		It("turns a label back into its class", func() {
			for _, c := range classOrder {
				Expect(classFromLabel(c.Label())).To(Equal(c))
			}
			Expect(classFromLabel("nonsense")).To(Equal(ClassFollow))
		})

		It("knows which classes copy rows", func() {
			for _, c := range []Class{ClassFull, ClassDriving, ClassFollow, ClassParent} {
				Expect(c.CopiesRows()).To(BeTrue(), string(c))
			}
			Expect(ClassStructure.CopiesRows()).To(BeFalse())
			Expect(ClassIgnore.CopiesRows()).To(BeFalse())
		})

		It("knows the valid classes", func() {
			Expect(validClass(ClassStructure)).To(BeTrue())
			Expect(validClass(ClassParent)).To(BeTrue())
			Expect(validClass(Class("half"))).To(BeFalse())
		})
	})
})

var _ = Describe("The selection plan", func() {
	It("needs at least one driving table", func() {
		c := shopCatalog()
		_, err := NewSelector(c, BuildGraph(c, nil), &Profile{}, SuggestedChoices(c, Suggest(c, BuildGraph(c, nil))), 1, "pg_temp")
		Expect(err).To(MatchError(ContainSubstring("choose at least one driving table")))
	})

	It("refuses a driving percentage outside 0-100", func() {
		c := shopCatalog()
		_, err := NewSelector(c, BuildGraph(c, nil), &Profile{}, shopChoices(c, 120), 1, "pg_temp")
		Expect(err).To(HaveOccurred())
	})

	It("follows relationships down into Follow tables, never into Full or driving ones", func() {
		x := shopSelector(10, nil)
		down := edgeList(x.down)
		Expect(down).To(ContainElements("orders → customers", "addresses → customers", "order_lines → orders", "orders → addresses"))
		Expect(down).NotTo(ContainElement("customers → addresses")) // customers is driving
		Expect(down).NotTo(ContainElement("addresses → countries")) // countries is Full
	})

	It("takes no rows down into a Parent only table", func() {
		x := shopSelector(10, map[string]Class{"addresses": ClassParent})
		for _, e := range x.down {
			Expect(e.Child).NotTo(Equal("addresses"))
		}
		// its own parents still come along (up), and its rows still lead to orders
		Expect(edgeList(x.up)).To(ContainElements("addresses → countries", "addresses → customers"))
		Expect(edgeList(x.down)).To(ContainElement("orders → addresses"))
	})

	It("leaves out Ignore tables and reports the relationships to them", func() {
		x := shopSelector(10, map[string]Class{"products": ClassIgnore})
		Expect(x.Tables).NotTo(HaveKey("products"))
		Expect(edgeList(x.ignored)).To(ContainElement("order_lines → products"))
	})

	It("selects no rows for a Structure only table and follows nothing through it", func() {
		x := shopSelector(10, map[string]Class{"products": ClassStructure})
		Expect(x.Tables).NotTo(HaveKey("products"))
		for _, e := range append(x.down, x.up...) {
			Expect(e.Parent).NotTo(Equal("products"))
			Expect(e.Child).NotTo(Equal("products"))
		}
		Expect(edgeList(x.ignored)).To(ContainElement("order_lines → products"))
	})

	It("says that a foreign key to a Structure only table is created NOT VALID", func() {
		x := shopSelector(10, map[string]Class{"products": ClassStructure, "orders": ClassIgnore})
		var toProducts, toOrders *Edge
		for _, e := range x.ignored {
			switch e.Parent {
			case "products":
				toProducts = e
			case "orders":
				toOrders = e
			}
		}
		Expect(x.noParentNotice(toProducts, 12)).To(Equal("12 rows point to Structure only table products (foreign key order_lines_product_fk): " +
			"copied unchanged; the foreign key is created NOT VALID (new rows are checked)"))
		Expect(x.noParentNotice(toOrders, 3)).To(ContainSubstring("point to ignored table orders"))
		vfk := &Edge{Virtual: true, Name: "v", Child: "order_lines", Parent: "products"}
		Expect(x.noParentNotice(vfk, 1)).To(ContainSubstring("the reference will point to nothing"))
	})

	It("still needs the parents of a real foreign key that is not followed", func() {
		c := shopCatalog()
		g := BuildGraph(c, &Profile{DoNotFollow: []string{"orders_address_fk"}})
		x, err := NewSelector(c, g, &Profile{}, shopChoices(c, 10), 1, "pg_temp")
		Expect(err).NotTo(HaveOccurred())
		Expect(edgeList(x.down)).NotTo(ContainElement("orders → addresses"))
		Expect(edgeList(x.up)).To(ContainElement("orders → addresses"))
	})

	It("lists rows per source with the largest first", func() {
		Expect(countsText(map[string]int64{"addresses": 284, "orders": 1200})).To(Equal("orders 1,200 · addresses 284"))
	})
})

var _ = Describe("Small helpers", func() {
	DescribeTable("ParsePercent",
		func(in string, want float64, ok bool) {
			v, err := ParsePercent(in)
			if ok {
				Expect(err).NotTo(HaveOccurred())
				Expect(v).To(Equal(want))
			} else {
				Expect(err).To(HaveOccurred())
			}
		},
		Entry("a whole number", "10", 10.0, true),
		Entry("a decimal point", "12.5", 12.5, true),
		Entry("a decimal comma", "12,5", 12.5, true),
		Entry("with a % sign", " 1 % ", 1.0, true),
		Entry("zero", "0", 0.0, false),
		Entry("above 100", "101", 0.0, false),
		Entry("not a number", "ten", 0.0, false),
	)

	It("writes counts with thousands separators", func() {
		Expect(fmtCount(47645)).To(Equal("47,645"))
		Expect(fmtCount(-1234567)).To(Equal("-1,234,567"))
		Expect(fmtCount(999)).To(Equal("999"))
	})

	It("splits a column list", func() {
		Expect(SplitColumns(" a, b ,,c ")).To(Equal([]string{"a", "b", "c"}))
	})

	It("quotes identifiers", func() {
		Expect(quoteIdent(`we"ird`)).To(Equal(`"we""ird"`))
	})
})
