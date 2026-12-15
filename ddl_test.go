package main

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("The structure plan", func() {
	Describe("foreign keys to a Structure only table", func() {
		var pl *planner
		str := func(s string) *string { return &s }

		BeforeEach(func() {
			pl = &planner{src: "shop", structOnly: map[string]bool{"products": true},
				othersStr: map[string]map[string]bool{"stock": {"items": true}}}
		})

		It("are the keys of a table with rows to such a table, in this or another schema", func() {
			Expect(pl.toStructureOnly("order_lines", str("shop"), str("products"))).To(BeTrue())
			Expect(pl.toStructureOnly("order_lines", str("stock"), str("items"))).To(BeTrue())
			Expect(pl.toStructureOnly("order_lines", str("shop"), str("orders"))).To(BeFalse())
		})

		It("are not those of a Structure only table itself (it has no rows to check)", func() {
			Expect(pl.toStructureOnly("products", str("shop"), str("products"))).To(BeFalse())
		})

		It("get NOT VALID, once", func() {
			sql := `ALTER TABLE "t"."order_lines" ADD CONSTRAINT "fk" FOREIGN KEY (product_id) REFERENCES products(id)`
			Expect(notValidFK(sql, "FOREIGN KEY (product_id) REFERENCES products(id)")).To(Equal(sql + " NOT VALID"))
			Expect(notValidFK(sql+" NOT VALID", "FOREIGN KEY (product_id) REFERENCES products(id) NOT VALID")).To(Equal(sql + " NOT VALID"))
		})

		It("are named in the audit report, also when one could not be created", func() {
			plan := &StructurePlan{Post: []Step{
				{Kind: "foreign key", Name: "order_lines_product_fk", Skip: notValidSkip},
				{Kind: "foreign key", Name: "stock_item_fk", Skip: notValidSkip},
				{Kind: "foreign key", Name: "orders_customer_fk"},
			}}
			rep := &BuildReport{Warnings: []string{"foreign key stock_item_fk skipped (" + notValidSkip + "): ERROR: cannot add NOT VALID"}}
			Expect(NotValidAudit(plan, rep)).To(Equal("1 created NOT VALID (they point to Structure only tables; the copied rows are not checked, new rows are): " +
				"order_lines_product_fk; 1 could not be created NOT VALID and are missing: stock_item_fk"))
			Expect(NotValidAudit(&StructurePlan{}, nil)).To(Equal("none"))
		})

		It("leave a NOT ENFORCED key as it is (PostgreSQL 18 never checks it)", func() {
			sql := `ALTER TABLE "t"."order_lines" ADD CONSTRAINT "fk" FOREIGN KEY (product_id) REFERENCES products(id) NOT ENFORCED`
			Expect(notValidFK(sql, "FOREIGN KEY (product_id) REFERENCES products(id) NOT ENFORCED")).To(Equal(sql))
		})
	})
})
