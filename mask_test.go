package main

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// The masking itself runs as SQL in the target (pgTestBuilder's functions);
// these specs cover what is decided in Go: detection by name, which methods
// fit a column, the suggested rule, key groups and the bulk actions of the
// Masking tab. The masked values are checked with a database (phase 2).

var _ = Describe("Masking", func() {
	var (
		c    *Catalog
		pol  *MaskPolicy
		cols map[string]*ColInfo
	)

	BeforeEach(func() {
		c = shopCatalog()
		pol = testPolicy()
		cols = DetectColumns(c, pol, nil)
	})

	Describe("detection by name", func() {
		DescribeTable("finds the category",
			func(id, category string) {
				Expect(cols[id].Category).To(Equal(category))
			},
			Entry("an email column", "customers.email", "email"),
			Entry("a BSN", "customers.bsn", "bsn"),
			Entry("a postcode", "addresses.postcode", "postcode"),
			Entry("a city", "addresses.city", "city"),
			Entry("a last name", "employees.last_name", "last_name"),
		)

		It("never takes a reference (…_id) for personal data", func() {
			Expect(cols["orders.customer_id"].Category).To(BeEmpty())
			Expect(cols["addresses.customer_id"].Category).To(BeEmpty())
		})

		It("marks keys: primary keys, foreign keys and the columns they refer to", func() {
			Expect(cols["customers.id"].Key).To(BeTrue())
			Expect(cols["customers.id"].KeyReason).To(Equal("primary key"))
			Expect(cols["orders.customer_id"].KeyReason).To(Equal("foreign key orders_customer_fk"))
			Expect(cols["customers.email"].Key).To(BeFalse())
		})

		It("counts a virtual foreign key as a key too", func() {
			v := []VirtualFK{{Name: "notes_vfk", Child: "customer_notes", ChildColumns: []string{"customer_id"},
				Parent: "customers", ParentColumns: []string{"id"}}}
			Expect(DetectColumns(c, pol, v)["customer_notes.customer_id"].KeyReason).To(Equal("virtual foreign key notes_vfk"))
		})
	})

	Describe("methods per column", func() {
		names := func(ms []*MethodInfo) []string {
			out := make([]string, len(ms))
			for i, m := range ms {
				out[i] = m.Name
			}
			return out
		}

		It("allows only key-safe methods on key columns", func() {
			Expect(names(MethodsFor("number", true, true))).To(ConsistOf("key_map", "keep", "not_sensitive"))
			Expect(names(MethodsFor("text", true, false))).To(ConsistOf("key_map", "key_hash", "keep", "not_sensitive"))
		})

		It("does not offer NULL on a NOT NULL column", func() {
			Expect(names(MethodsFor("text", false, true))).NotTo(ContainElement("null"))
			Expect(names(MethodsFor("text", false, false))).To(ContainElement("null"))
		})

		It("offers JSON only for JSON columns", func() {
			Expect(names(MethodsFor("json", false, false))).To(ContainElement("json"))
			Expect(names(MethodsFor("text", false, false))).NotTo(ContainElement("json"))
		})

		It("applies element methods to arrays, but no key methods", func() {
			m := names(MethodsFor("array:text", false, false))
			Expect(m).To(ContainElements("fake_email", "shuffle"))
			Expect(m).NotTo(ContainElement("key_map"))
		})

		DescribeTable("maps a PostgreSQL type to a family",
			func(typ, family string) { Expect(typeFamilyOf(typ)).To(Equal(family)) },
			Entry(nil, "character varying(80)", "text"),
			Entry(nil, "numeric(10,2)", "number"),
			Entry(nil, "timestamp with time zone", "date"),
			Entry(nil, "jsonb", "json"),
			Entry(nil, "inet", "inet"),
			Entry(nil, "text[]", "array:text"),
			Entry(nil, "uuid", "other"),
		)
	})

	Describe("the suggested rule", func() {
		suggest := func(id string) string {
			r, ok := suggestRule(c, pol, cols[id])
			if !ok {
				return "-"
			}
			return r.Method
		}

		It("is the category's method", func() {
			Expect(suggest("addresses.postcode")).To(Equal("fake_postcode"))
			Expect(suggest("customers.email")).To(Equal("fake_email")) // UNIQUE, but fake_email keeps values apart
		})

		It("is a one-to-one map on a UNIQUE column whose method could make duplicates", func() {
			Expect(suggest("customers.bsn")).To(Equal("key_map"))
		})

		It("is key-safe on a key column", func() {
			key := &ColInfo{Table: "customers", Column: "email", Type: "text", Family: "text", Category: "email", Key: true}
			r, ok := suggestRule(c, pol, key)
			Expect(ok).To(BeTrue())
			Expect(r.Method).To(Equal("key_hash"))
			key.Category, key.Family = "bsn", "number"
			r, _ = suggestRule(c, pol, key)
			Expect(r.Method).To(Equal("key_map"))
		})

		It("falls back to the policy's catch-all when the method does not fit, and says why", func() {
			pol.FallbackMethod = "type4type"
			odd := &ColInfo{Table: "customers", Column: "geboortedatum", Type: "text", Family: "text", Category: "birth_date"}
			r, ok := suggestRule(c, pol, odd)
			Expect(ok).To(BeTrue())
			Expect(r.Method).To(Equal("type4type"))
			Expect(r.Reason).To(Equal("fallback (birth_date: date_shift does not fit text)"))
		})

		It("has no rule when nothing fits", func() {
			pol.FallbackMethod = ""
			odd := &ColInfo{Table: "customers", Column: "geboortedatum", Type: "text", Family: "text", Category: "birth_date"}
			_, ok := suggestRule(c, pol, odd)
			Expect(ok).To(BeFalse())
		})
	})

	Describe("the masking plan of a Build", func() {
		var prof *Profile
		all := func(string) bool { return true }

		BeforeEach(func() {
			prof = &Profile{ColumnRules: map[string]ColumnRule{}}
		})

		It("warns for a sensitive-looking column without a rule", func() {
			prof.ColumnRules["customers.email"] = ColumnRule{Method: "fake_email"}
			m, err := NewMasker(c, cols, prof, pol, all, "ptb_fn")
			Expect(err).NotTo(HaveOccurred())
			Expect(m.Lookup("customers.email").Status).To(Equal(MaskMasked))
			Expect(m.Lookup("customers.bsn").Status).To(Equal(MaskNoRule))
			Expect(m.Warnings()).To(ContainElement(ContainSubstring("customers.bsn (bsn): sensitive-looking, no rule: copied unmasked")))
		})

		It("masks a whole key group with the rule of the primary key", func() {
			prof.ColumnRules["customers.id"] = ColumnRule{Method: "key_map"}
			m, err := NewMasker(c, cols, prof, pol, all, "ptb_fn")
			Expect(err).NotTo(HaveOccurred())
			for _, id := range []string{"orders.customer_id", "addresses.customer_id", "customers.parent_customer_id"} {
				mc := m.Lookup(id)
				Expect(mc).NotTo(BeNil(), id)
				Expect(mc.Status).To(Equal(MaskMasked), id)
				Expect(mc.Via).To(Equal("customers.id"), id)
				Expect(mc.KeyGroup).To(Equal("customers.id"), id)
			}
		})

		It("does not apply conflicting rules in one key group", func() {
			prof.ColumnRules["customers.id"] = ColumnRule{Method: "key_map"}
			prof.ColumnRules["orders.customer_id"] = ColumnRule{Method: "key_map", Options: map[string]any{"offset": 7}}
			m, _ := NewMasker(c, cols, prof, pol, all, "ptb_fn")
			Expect(m.Lookup("customers.id").Status).To(Equal(MaskNotApplied))
			Expect(m.Lookup("customers.id").Note).To(ContainSubstring("conflicting rules in key group"))
		})

		It("does not apply a method that is not allowed on a key", func() {
			prof.ColumnRules["orders.customer_id"] = ColumnRule{Method: "noise"}
			m, _ := NewMasker(c, cols, prof, pol, all, "ptb_fn")
			Expect(m.Lookup("orders.customer_id").Status).To(Equal(MaskNotApplied))
			Expect(m.Lookup("orders.customer_id").Note).To(ContainSubstring("not allowed on keys"))
		})

		It("notes the risk of duplicates on a UNIQUE column", func() {
			prof.ColumnRules["customers.bsn"] = ColumnRule{Method: "fake_bsn"}
			m, _ := NewMasker(c, cols, prof, pol, all, "ptb_fn")
			Expect(m.Lookup("customers.bsn").Note).To(ContainSubstring("can produce duplicates"))
		})

		It("leaves out tables that are not copied", func() {
			prof.ColumnRules["customers.email"] = ColumnRule{Method: "fake_email"}
			m, _ := NewMasker(c, cols, prof, pol, func(t string) bool { return t != "customers" }, "ptb_fn")
			Expect(m.Lookup("customers.email")).To(BeNil())
		})
	})

	Describe("the bulk actions of the Masking tab", func() {
		list := func(ids ...string) []*ColInfo {
			out := make([]*ColInfo, len(ids))
			for i, id := range ids {
				out[i] = cols[id]
			}
			return out
		}

		It("Reset to suggestions overwrites own choices and removes rules of other columns", func() {
			rules := map[string]ColumnRule{
				"addresses.postcode": {Method: "hash"},          // own choice
				"addresses.city":     {Method: "fake_city"},     // already the suggestion
				"orders.order_date":  {Method: "date_truncate"}, // not sensitive-looking
			}
			plan := planMaskReset(c, pol, list("addresses.postcode", "addresses.city", "orders.order_date", "customers.email"), rules)
			Expect(plan.changed).To(ConsistOf("addresses.postcode", "customers.email"))
			Expect(plan.set["addresses.postcode"].Method).To(Equal("fake_postcode"))
			Expect(plan.removed).To(ConsistOf("orders.order_date"))
			Expect(plan.unmasked).To(BeEmpty())
			Expect(plan.same).To(Equal(1))
		})

		It("Reset to suggestions removes the rule of a sensitive column no method fits, and says so", func() {
			pol.FallbackMethod = ""
			odd := &ColInfo{Table: "customers", Column: "geboortedatum", Type: "text", Family: "text", Category: "birth_date"}
			plan := planMaskReset(c, pol, []*ColInfo{odd}, map[string]ColumnRule{"customers.geboortedatum": {Method: "hash"}})
			Expect(plan.removed).To(ConsistOf("customers.geboortedatum"))
			Expect(plan.unmasked).To(ConsistOf("customers.geboortedatum"))
		})

		It("No masking names the sensitive-looking and key columns", func() {
			rules := map[string]ColumnRule{
				"customers.email":   {Method: "fake_email"},
				"customers.id":      {Method: "key_map"},
				"orders.order_date": {Method: "date_shift"},
			}
			withRule, sensitive, keys := planNoMasking(list("customers.email", "customers.id", "orders.order_date", "customers.name"), rules)
			Expect(withRule).To(ConsistOf("customers.email", "customers.id", "orders.order_date"))
			Expect(sensitive).To(ConsistOf("customers.email"))
			Expect(keys).To(ConsistOf("customers.id"))
		})

		It("shortens long lists of names", func() {
			Expect(nameList([]string{"a", "b", "c"}, 5)).To(Equal("a, b, c"))
			Expect(nameList([]string{"a", "b", "c", "d"}, 2)).To(Equal("a, b and 2 more"))
		})
	})
})
