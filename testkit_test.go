package main

// Test helpers: a small shop schema in memory, as ReadCatalog would give it.
//
//	countries (8)          lookup
//	currencies (4)         lookup
//	app_settings (5)       no relationships
//	employees (50)         employee_code UNIQUE, manager_employee_id without a foreign key
//	categories (20)        referred to by products.category_id (no foreign key)
//	audit_log (20,000)     no relationships
//	customers (1,000)      address_id -> addresses (required), parent_customer_id -> customers,
//	                       currency_code -> currencies; email and bsn UNIQUE
//	addresses (2,000)      country_code -> countries (required), customer_id -> customers (owner)
//	products (500)         category_id (no foreign key)
//	orders (3,000)         customer_id -> customers, address_id -> addresses (both required)
//	order_lines (9,000)    order_id -> orders, product_id -> products (both required)
//	customer_notes (4,000) customer_id without a foreign key

func tcol(name, typ string, notNull bool) Column {
	return Column{Name: name, Type: typ, NotNull: notNull}
}

func ttable(name string, rows int64, pk []string, cols ...Column) *Table {
	t := &Table{Name: name, Schema: "shop", Rel: name, Rows: rows, RowsKnown: true, PK: pk, Columns: cols}
	if len(pk) > 0 {
		t.UniqueKeys = [][]string{pk}
	}
	return t
}

func tunique(t *Table, cols ...string) *Table {
	t.UniqueKeys = append(t.UniqueKeys, cols)
	return t
}

func tfk(name, child string, ccols []string, parent string, pcols []string, required bool) *FK {
	return &FK{Name: name, Child: child, ChildCols: ccols, ParentSchema: "shop", Parent: parent, ParentCols: pcols,
		Required: required, Enforced: true}
}

func newTestCatalog(tables []*Table, fks []*FK) *Catalog {
	c := &Catalog{Schema: "shop", Tables: map[string]*Table{}, FKs: fks}
	for _, t := range tables {
		c.Tables[t.Name] = t
	}
	c.link()
	return c
}

func shopCatalog() *Catalog {
	id := []string{"id"}
	return newTestCatalog([]*Table{
		ttable("countries", 8, []string{"code"}, tcol("code", "text", true), tcol("name", "text", true)),
		ttable("currencies", 4, []string{"code"}, tcol("code", "text", true)),
		ttable("app_settings", 5, []string{"key"}, tcol("key", "text", true), tcol("value", "text", false)),
		tunique(ttable("employees", 50, id, tcol("id", "integer", true), tcol("employee_code", "text", true),
			tcol("manager_employee_id", "integer", false), tcol("last_name", "text", false)), "employee_code"),
		ttable("categories", 20, id, tcol("id", "integer", true), tcol("name", "text", true)),
		ttable("audit_log", 20_000, id, tcol("id", "bigint", true), tcol("message", "text", false)),
		tunique(tunique(ttable("customers", 1_000, id, tcol("id", "integer", true), tcol("name", "text", true),
			tcol("email", "text", false), tcol("bsn", "text", false), tcol("address_id", "integer", true),
			tcol("parent_customer_id", "integer", false), tcol("currency_code", "text", false)), "email"), "bsn"),
		ttable("addresses", 2_000, id, tcol("id", "integer", true), tcol("street", "text", false),
			tcol("postcode", "text", false), tcol("city", "text", false), tcol("country_code", "text", true),
			tcol("customer_id", "integer", false)),
		ttable("products", 500, id, tcol("id", "integer", true), tcol("name", "text", true), tcol("category_id", "integer", false)),
		ttable("orders", 3_000, id, tcol("id", "integer", true), tcol("customer_id", "integer", true),
			tcol("address_id", "integer", true), tcol("order_date", "date", true)),
		ttable("order_lines", 9_000, id, tcol("id", "integer", true), tcol("order_id", "integer", true),
			tcol("product_id", "integer", true), tcol("quantity", "integer", true)),
		ttable("customer_notes", 4_000, id, tcol("id", "integer", true), tcol("customer_id", "integer", true),
			tcol("body", "text", false), tcol("customer_ref", "bigint", false)),
	}, []*FK{
		tfk("customers_address_fk", "customers", []string{"address_id"}, "addresses", id, true),
		tfk("customers_parent_fk", "customers", []string{"parent_customer_id"}, "customers", id, false),
		tfk("customers_currency_fk", "customers", []string{"currency_code"}, "currencies", []string{"code"}, false),
		tfk("addresses_country_fk", "addresses", []string{"country_code"}, "countries", []string{"code"}, true),
		tfk("addresses_owner_fk", "addresses", []string{"customer_id"}, "customers", id, false),
		tfk("orders_customer_fk", "orders", []string{"customer_id"}, "customers", id, true),
		tfk("orders_address_fk", "orders", []string{"address_id"}, "addresses", id, true),
		tfk("order_lines_order_fk", "order_lines", []string{"order_id"}, "orders", id, true),
		tfk("order_lines_product_fk", "order_lines", []string{"product_id"}, "products", id, true),
	})
}

// shopChoices: the suggestion, with customers driving at pct %.
func shopChoices(c *Catalog, pct float64) map[string]*TableChoice {
	ch := SuggestedChoices(c, Suggest(c, BuildGraph(c, nil)))
	ch["customers"] = &TableChoice{Class: ClassDriving, Percent: pct}
	return ch
}

// shopSelector: a Selector for the shop with customers driving at pct %; with
// extra classes per table (e.g. addresses: Parent only).
func shopSelector(pct float64, classes map[string]Class) *Selector {
	c := shopCatalog()
	ch := shopChoices(c, pct)
	for n, cl := range classes {
		ch[n] = &TableChoice{Class: cl}
	}
	x, err := NewSelector(c, BuildGraph(c, nil), &Profile{}, ch, 42, "pg_temp")
	if err != nil {
		panic(err)
	}
	return x
}

// edgeList: "child → parent" of a list of relationships.
func edgeList(es []*Edge) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.Child + " → " + e.Parent
	}
	return out
}

// testPolicy: the built-in default policy, ready for use.
func testPolicy() *MaskPolicy {
	p := DefaultPolicy()
	if err := p.compile(); err != nil {
		panic(err)
	}
	return p
}
