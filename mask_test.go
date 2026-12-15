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

		It("Set method offers every non-key method that fits at least one column, with the count", func() {
			methods, fits := bulkMethods(list("customers.email", "orders.order_date", "customers.id"))
			var names []string
			for _, m := range methods {
				names = append(names, m.Name)
			}
			Expect(names).To(ContainElements("fake_email", "date_shift", "not_sensitive", "keep"))
			Expect(names).NotTo(ContainElement("key_map"))
			Expect(names).NotTo(ContainElement("key_hash"))
			Expect(fits["not_sensitive"]).To(Equal(3)) // fits a key column too
			Expect(fits["fake_email"]).To(Equal(1))
		})

		It("Set method gives the shown columns the method and skips those it does not fit", func() {
			rules := map[string]ColumnRule{
				"customers.email":  {Method: "fake_email"},
				"customers.name":   {Method: "not_sensitive"},
				"addresses.street": {Method: "lorem"},
			}
			plan := planSetMethod(pol, list("customers.email", "customers.name", "addresses.street", "customers.id", "orders.order_date"), rules, "not_sensitive", false)
			Expect(plan.changed).To(ConsistOf("customers.email", "addresses.street", "customers.id", "orders.order_date"))
			Expect(plan.same).To(Equal(1))
			Expect(plan.overwritten).To(Equal(2))
			Expect(plan.skipped).To(BeEmpty())

			plan = planSetMethod(pol, list("customers.email", "customers.id", "orders.order_date"), rules, "lorem", false)
			Expect(plan.changed).To(ConsistOf("customers.email"))
			Expect(plan.skipped).To(ConsistOf("customers.id: key column", "orders.order_date: type date"))
		})

		It("Set method takes the policy's options when it is the method of the column's category", func() {
			pol.Categories["email"] = CategoryRule{Method: "fake_email", Options: map[string]any{"domain": "test.invalid"}}
			plan := planSetMethod(pol, list("customers.email"), nil, "fake_email", false)
			Expect(plan.set["customers.email"].Options).To(HaveKeyWithValue("domain", "test.invalid"))
		})

		It("Set method does not offer NULL for a NOT NULL column", func() {
			plan := planSetMethod(pol, list("orders.order_date"), nil, "null", false)
			Expect(plan.skipped).To(ConsistOf("orders.order_date: NOT NULL"))
		})

		It("shortens long lists of names", func() {
			Expect(nameList([]string{"a", "b", "c"}, 5)).To(Equal("a, b, c"))
			Expect(nameList([]string{"a", "b", "c", "d"}, 2)).To(Equal("a, b and 2 more"))
		})
	})
})

var _ = Describe("Unique-safe masking on UNIQUE columns", func() {
	var (
		c    *Catalog
		pol  *MaskPolicy
		cols map[string]*ColInfo
	)

	BeforeEach(func() {
		sup := ttable("suppliers", 5000, []string{"id"}, tcol("id", "integer", true),
			tcol("company_name", "character varying(30)", true), tcol("username", "text", true),
			tcol("contact_name", "text", true), tcol("code", "text", true), tcol("phone", "text", false),
			tcol("login_ip", "text", false), tcol("city", "text", false))
		sup.UniqueKeys = append(sup.UniqueKeys, []string{"company_name"}, []string{"username"},
			[]string{"contact_name"}, []string{"code"}, []string{"phone"})
		c = newTestCatalog([]*Table{sup}, nil)
		pol = testPolicy()
		cols = DetectColumns(c, pol, nil)
	})

	suggest := func(id string) string {
		r, _ := suggestRule(c, pol, cols[id])
		return r.Method
	}

	It("detects logins by their exact column name only", func() {
		Expect(cols["suppliers.username"].Category).To(Equal("username"))
		Expect(cols["suppliers.login_ip"].Category).NotTo(Equal("username"))
	})

	It("keeps the own method of a UNIQUE name, company or login column (no key_map)", func() {
		Expect(suggest("suppliers.company_name")).To(Equal("fake_company"))
		Expect(suggest("suppliers.username")).To(Equal("fake_username"))
		Expect(suggest("suppliers.contact_name")).To(Equal("fake_full_name"))
	})

	It("still gives key_map to a UNIQUE column whose method is bound to a format", func() {
		Expect(suggest("suppliers.phone")).To(Equal("key_map"))
	})

	It("numbers equal masked values, grouped on the stem when the column has a length", func() {
		prof := &Profile{ColumnRules: map[string]ColumnRule{
			"suppliers.company_name": {Method: "fake_company"}, "suppliers.contact_name": {Method: "fake_full_name"},
			"suppliers.code": {Method: "type4type"}, "suppliers.city": {Method: "fake_city"},
		}}
		m, err := NewMasker(c, cols, prof, pol, func(string) bool { return true }, "fn")
		Expect(err).NotTo(HaveOccurred())

		company := m.ColumnExpr("suppliers", "company_name", `c."company_name"`)
		Expect(company).To(ContainSubstring("fn.ptb_nth("))
		Expect(company).To(ContainSubstring("row_number() OVER (PARTITION BY rtrim(left("))
		Expect(company).To(ContainSubstring(", 23)) ORDER BY c.\"company_name\"), 'company', 30, "))

		contact := m.ColumnExpr("suppliers", "contact_name", `c."contact_name"`)
		Expect(contact).To(ContainSubstring("'name', 0, "))
		Expect(contact).NotTo(ContainSubstring("left("))

		Expect(m.ColumnExpr("suppliers", "code", `c."code"`)).To(ContainSubstring("fn.ptb_fpe("))
		Expect(m.ColumnExpr("suppliers", "city", `c."city"`)).NotTo(ContainSubstring("ptb_nth")) // not UNIQUE

		Expect(m.Lookup("suppliers.company_name").Note).To(Equal("column is UNIQUE: equal values get a number"))
		Expect(m.Lookup("suppliers.code").Note).To(Equal("one-to-one: column is UNIQUE"))
		Expect(m.Lookup("suppliers.code").Effective).To(HaveKeyWithValue("unique", "one-to-one"))
	})

	It("adds a counter to every value when the rule asks for it, also on a column that is not UNIQUE", func() {
		prof := &Profile{ColumnRules: map[string]ColumnRule{
			"suppliers.city":         {Method: "fake_city", Options: map[string]any{"counter": true}},
			"suppliers.company_name": {Method: "fake_company", Options: map[string]any{"counter": true}},
		}}
		m, err := NewMasker(c, cols, prof, pol, func(string) bool { return true }, "fn")
		Expect(err).NotTo(HaveOccurred())
		city := m.ColumnExpr("suppliers", "city", `c."city"`)
		Expect(city).To(ContainSubstring("fn.ptb_counter("))
		Expect(city).To(ContainSubstring("row_number() OVER (ORDER BY fn.ptb_u(ptbk.k, 'counter', "))
		Expect(city).To(ContainSubstring("length((count(*) OVER ())::text), 'name', 0)"))
		company := m.ColumnExpr("suppliers", "company_name", `c."company_name"`)
		Expect(company).To(ContainSubstring("'company', 30)")) // the counter wins over the numbering
		Expect(company).NotTo(ContainSubstring("ptb_nth"))
		Expect(m.Lookup("suppliers.city").Note).To(Equal("counter: every value unique"))
		Expect(m.Lookup("suppliers.city").Effective).To(HaveKey("counter"))
	})

	It("shows the notes about uniqueness without a warning sign", func() {
		Expect(infoNote("counter: every value unique")).To(BeTrue())
		Expect(infoNote("one-to-one: column is UNIQUE")).To(BeTrue())
		Expect(infoNote("column is UNIQUE and Fake BSN can produce duplicates: the Build fails and rolls back if one occurs")).To(BeFalse())
		Expect(infoNote("fallback (birth_date: date_shift does not fit text); counter: every value unique")).To(BeFalse())
	})

	It("offers the counter only for name, company, address and login methods", func() {
		Expect(counterAllowed("fake_company", "text")).To(BeTrue())
		Expect(counterAllowed("fake_username", "text")).To(BeTrue())
		Expect(counterAllowed("fake_phone", "text")).To(BeFalse())
		Expect(counterAllowed("type4type", "text")).To(BeFalse())
		Expect(withCounter(map[string]any{"x": 1}, true)).To(Equal(map[string]any{"x": 1, "counter": true}))
		Expect(withCounter(map[string]any{"counter": true}, false)).To(BeNil())
	})

	It("lets Set method give the counter too, only where it fits", func() {
		list := []*ColInfo{cols["suppliers.city"], cols["suppliers.phone"]}
		plan := planSetMethod(pol, list, nil, "fake_city", true)
		Expect(plan.set["suppliers.city"].Options).To(HaveKeyWithValue("counter", true))
		plan = planSetMethod(pol, list, nil, "type4type", true)
		Expect(plan.set["suppliers.phone"].Options).NotTo(HaveKey("counter"))
	})

	It("adds the login detector to a policy file that has none, in memory", func() {
		dir := GinkgoT().TempDir()
		p := DefaultPolicy()
		p.NameDetectors = p.NameDetectors[1:] // an older file: no username detector
		Expect(p.Save(dir + "/old.json")).To(Succeed())
		q, err := LoadPolicy(dir, "old")
		Expect(err).NotTo(HaveOccurred())
		Expect(q.NameDetectors[0].Category).To(Equal("username"))
		Expect(q.Extended).To(HaveLen(1))
		r, err := LoadPolicy(dir, "default") // written with the defaults: has it already
		Expect(err).NotTo(HaveOccurred())
		Expect(r.Extended).To(BeEmpty())
	})
})
