package main

import (
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Temporary source indexes", func() {
	Describe("the share a down step reads", func() {
		It("is the percentage of a driving parent, as an estimate", func() {
			share, exact := stepShare(shopSelector(1, nil), nil, "customers")
			Expect(share).To(BeNumerically("~", 0.01, 1e-9))
			Expect(exact).To(BeFalse())
		})

		It("is everything for a Full parent", func() {
			share, _ := stepShare(shopSelector(1, nil), nil, "countries")
			Expect(share).To(Equal(1.0))
		})

		It("is the highest driving percentage for a Follow parent (the cautious estimate)", func() {
			x := shopSelector(1, nil)
			x.Tables["products"].Class, x.Tables["products"].Percent = ClassDriving, 5
			share, _ := stepShare(x, nil, "orders")
			Expect(share).To(BeNumerically("~", 0.05, 1e-9))
		})

		It("comes from the last Calculate when there is one", func() {
			last := &SelectionResult{Tables: map[string]*TableResult{
				"orders": {SourceRows: 3_000, Child: 24, Parent: 6},
			}}
			share, exact := stepShare(shopSelector(10, nil), last, "orders")
			Expect(share).To(BeNumerically("~", 0.01, 1e-9))
			Expect(exact).To(BeTrue())
		})
	})

	DescribeTable("the 2% rule: an index is only proposed below 2%",
		func(pct float64, proposed bool) {
			share, _ := stepShare(shopSelector(pct, nil), nil, "customers")
			Expect(share < srcIdxMaxShare).To(Equal(proposed))
		},
		Entry("at 0.1%", 0.1, true),
		Entry("at 1%", 1.0, true),
		Entry("at 1.9%", 1.9, true),
		Entry("not at 2% itself", 2.0, false),
		Entry("not at 10%", 10.0, false),
	)

	It("adds up the time of the down steps of one relationship", func() {
		last := &SelectionResult{Steps: []StepTime{
			{Step: "Down, round 1: customers → orders", D: 3 * time.Second},
			{Step: "Down, round 2: customers → orders", D: 2 * time.Second},
			{Step: "Down, round 1: orders → order_lines", D: 7 * time.Second},
			{Step: "Up, round 1: orders → customers", D: 9 * time.Second},
		}}
		Expect(stepTime(last, "customers", "orders")).To(Equal(5 * time.Second))
		Expect(stepTime(nil, "customers", "orders")).To(BeZero())
	})

	DescribeTable("the share as the window shows it",
		func(share float64, exact bool, want string) {
			Expect((&SourceIndex{Share: share, Exact: exact}).ShareText()).To(Equal(want))
		},
		Entry("below 0.1%", 0.0005, true, "reads <0.1%"),
		Entry("below 1%", 0.004, true, "reads ~0.4%"),
		Entry("1% or more", 0.0149, true, "reads ~1%"),
		Entry("an estimate", 0.01, false, "reads ~1% (estimate)"),
	)

	Describe("index names", func() {
		It("are nibptb_<table>_<columns>", func() {
			Expect(srcIdxName("orders", []string{"customer_id"})).To(Equal("nibptb_orders_customer_id"))
		})

		It("stay within 63 characters and apart when they are long", func() {
			long := strings.Repeat("x", 50)
			a := srcIdxName("purchase_order_lines", []string{long + "a"})
			b := srcIdxName("purchase_order_lines", []string{long + "b"})
			Expect(len(a)).To(BeNumerically("<=", maxIdentLen))
			Expect(a).To(HavePrefix("nibptb_"))
			Expect(a).NotTo(Equal(b))
		})
	})

	Describe("an existing index", func() {
		It("covers the columns when it starts with them, in any order", func() {
			Expect(covered([][]string{{"customer_id", "order_date"}}, []string{"customer_id"})).To(BeTrue())
			Expect(covered([][]string{{"supplier_id", "po_id"}}, []string{"po_id", "supplier_id"})).To(BeTrue())
		})

		It("does not cover them when they are not at the start", func() {
			Expect(covered([][]string{{"order_date", "customer_id"}}, []string{"customer_id"})).To(BeFalse())
			Expect(covered([][]string{{"po_id"}}, []string{"po_id", "supplier_id"})).To(BeFalse())
			Expect(covered(nil, []string{"customer_id"})).To(BeFalse())
		})
	})

	Describe("the SQL", func() {
		s := &SourceIndex{Table: "orders", Schema: "shop", Rel: "orders", Columns: []string{"customer_id"},
			Rows: 3_000_000, Via: []string{"orders → customers"}, Name: "nibptb_orders_customer_id"}

		It("creates and drops without write locks", func() {
			Expect(s.SQL()).To(Equal(`CREATE INDEX CONCURRENTLY IF NOT EXISTS "nibptb_orders_customer_id" ON "shop"."orders" ("customer_id")`))
			Expect(s.DropSQL()).To(Equal(`DROP INDEX CONCURRENTLY IF EXISTS "shop"."nibptb_orders_customer_id"`))
		})

		It("gives the DBA both statements, and the audit report a line", func() {
			sql := SourceIndexSQL([]*SourceIndex{s})
			Expect(sql).To(ContainSubstring("3,000,000 rows, orders → customers"))
			Expect(sql).To(ContainSubstring("-- afterwards:\nDROP INDEX CONCURRENTLY"))
			Expect(SourceIndexAudit(nil)).To(Equal("none"))
			Expect(SourceIndexAudit([]*SourceIndex{s})).To(HavePrefix("1 created on the source"))
		})
	})
})
