package main

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Virtual foreign keys", func() {
	var c *Catalog

	BeforeEach(func() {
		c = shopCatalog()
	})

	Describe("suggestions from column names", func() {
		keys := func(s []VFKSuggestion) []string {
			out := make([]string, len(s))
			for i, x := range s {
				out[i] = x.Key
			}
			return out
		}

		It("finds columns like customer_id that have no foreign key", func() {
			Expect(keys(SuggestVirtualFKs(c, nil, nil))).To(ContainElements(
				"customer_notes(customer_id)->customers(id)",
				"products(category_id)->categories(id)", // plural with -ies
			))
		})

		It("suggests a real self reference", func() {
			Expect(keys(SuggestVirtualFKs(c, nil, nil))).To(ContainElement("employees(manager_employee_id)->employees(id)"))
		})

		It("does not point a column to itself (the table's own unique key)", func() {
			for _, k := range keys(SuggestVirtualFKs(c, nil, nil)) {
				Expect(k).NotTo(Equal("employees(employee_code)->employees(employee_code)"))
			}
		})

		It("leaves out columns that already have a real foreign key", func() {
			for _, k := range keys(SuggestVirtualFKs(c, nil, nil)) {
				Expect(k).NotTo(HavePrefix("orders(customer_id)"))
				Expect(k).NotTo(HavePrefix("customers(currency_code)"))
			}
		})

		It("leaves out rejected suggestions and existing virtual foreign keys", func() {
			rejected := []string{"products(category_id)->categories(id)"}
			existing := []VirtualFK{{Name: "notes_vfk", Child: "customer_notes", ChildColumns: []string{"customer_id"},
				Parent: "customers", ParentColumns: []string{"id"}, Orphans: OrphansLeaveOut}}
			got := keys(SuggestVirtualFKs(c, existing, rejected))
			Expect(got).NotTo(ContainElement("products(category_id)->categories(id)"))
			Expect(got).NotTo(ContainElement("customer_notes(customer_id)->customers(id)"))
		})

		It("gives each suggestion a unique name", func() {
			seen := map[string]bool{}
			for _, s := range SuggestVirtualFKs(c, nil, nil) {
				Expect(seen[s.V.Name]).To(BeFalse(), s.V.Name)
				seen[s.V.Name] = true
				Expect(s.V.Name).To(HaveSuffix("_vfk"))
				Expect(s.V.Orphans).To(Equal(OrphansLeaveOut))
			}
		})
	})

	Describe("validation", func() {
		var v VirtualFK

		BeforeEach(func() {
			v = VirtualFK{Name: "notes_customer_vfk", Child: "customer_notes", ChildColumns: []string{"customer_id"},
				Parent: "customers", ParentColumns: []string{"id"}, Orphans: OrphansLeaveOut}
		})

		It("accepts a correct one", func() {
			Expect(ValidateVirtualFK(c, v, nil, "")).To(BeEmpty())
		})

		It("needs a name that is not taken", func() {
			v.Name = " "
			Expect(ValidateVirtualFK(c, v, nil, "").HasError()).To(BeTrue())
			v.Name = "orders_customer_fk"
			Expect(ValidateVirtualFK(c, v, nil, "").String()).To(ContainSubstring("name of a real foreign key"))
			v.Name = "dup"
			Expect(ValidateVirtualFK(c, v, []VirtualFK{{Name: "dup"}}, "").HasError()).To(BeTrue())
			Expect(ValidateVirtualFK(c, v, []VirtualFK{{Name: "dup"}}, "dup").HasError()).To(BeFalse()) // editing itself
		})

		It("refuses unknown tables and columns", func() {
			v.Parent = "clients"
			Expect(ValidateVirtualFK(c, v, nil, "").String()).To(ContainSubstring(`Parent table "clients" does not exist`))
			v.Parent, v.ChildColumns = "customers", []string{"klant_id"}
			Expect(ValidateVirtualFK(c, v, nil, "").String()).To(ContainSubstring(`no column "klant_id"`))
		})

		It("refuses types that do not match, and warns for related types", func() {
			v.ChildColumns = []string{"body"}
			is := ValidateVirtualFK(c, v, nil, "")
			Expect(is.HasError()).To(BeTrue())
			Expect(is.String()).To(ContainSubstring("Types do not match"))

			v.ChildColumns = []string{"customer_ref"} // bigint -> integer
			is = ValidateVirtualFK(c, v, nil, "")
			Expect(is.HasError()).To(BeFalse())
			Expect(is).To(HaveLen(1))
		})

		It("warns when the parent columns are not a unique key", func() {
			v.Parent, v.ParentColumns = "addresses", []string{"customer_id"}
			is := ValidateVirtualFK(c, v, nil, "")
			Expect(is.HasError()).To(BeFalse())
			Expect(is.String()).To(ContainSubstring("is not a unique key"))
		})

		It("refuses Set NULL for orphans on a NOT NULL column", func() {
			v.Orphans = OrphansSetNull
			Expect(ValidateVirtualFK(c, v, nil, "").String()).To(ContainSubstring("is NOT NULL"))
		})

		It("refuses a ';' in the condition", func() {
			v.Condition = "1=1; DROP TABLE customers"
			Expect(ValidateVirtualFK(c, v, nil, "").HasError()).To(BeTrue())
		})

		It("warns when a real foreign key already does the same", func() {
			v.Child = "orders"
			Expect(ValidateVirtualFK(c, v, nil, "").String()).To(ContainSubstring(`same relationship as the real foreign key "orders_customer_fk"`))
		})
	})

	It("counts orphans in SQL that only reads", func() {
		sql := OrphanSQL(c, VirtualFK{Child: "customer_notes", ChildColumns: []string{"customer_id"},
			Parent: "customers", ParentColumns: []string{"id"}, Condition: "body <> ''"})
		Expect(sql).To(HavePrefix("SELECT count(*)"))
		Expect(sql).To(ContainSubstring(`FROM "shop"."customer_notes" c`))
		Expect(sql).To(ContainSubstring(`(body <> '') AND c."customer_id" IS NOT NULL`))
	})
})
