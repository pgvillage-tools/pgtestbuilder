package main

import (
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Profiles", func() {
	var dir string

	BeforeEach(func() {
		dir = GinkgoT().TempDir()
	})

	It("are named after the source database and schemas", func() {
		src := ConnSettings{Host: "192.168.178.140", Port: "5432", Database: "nibble", Schema: "nibsec_10m"}
		Expect(ProfileFileName(src)).To(Equal("192.168.178.140_5432_nibble_nibsec_10m.json"))
	})

	It("give back on loading what was saved", func() {
		seed := uint64(22344566)
		p := &Profile{
			Seed:        &seed,
			Tables:      map[string]TableChoice{"customers": {Class: ClassDriving, Percent: 1}, "addresses": {Class: ClassParent}},
			VirtualFKs:  []VirtualFK{{Name: "notes_vfk", Child: "customer_notes", ChildColumns: []string{"customer_id"}, Parent: "customers", ParentColumns: []string{"id"}, Orphans: OrphansCopy}},
			DoNotFollow: []string{"orders_address_fk"},
			Rejected:    []string{"products(category_id)->categories(id)"},
			ColumnRules: map[string]ColumnRule{"customers.email": {Method: "fake_email"}},
		}
		path := filepath.Join(dir, "p.json")
		Expect(p.Save(path)).To(Succeed())
		q, err := LoadProfile(path)
		Expect(err).NotTo(HaveOccurred())
		Expect(*q.Seed).To(Equal(seed))
		Expect(q.Tables).To(Equal(p.Tables))
		Expect(q.VirtualFKs).To(Equal(p.VirtualFKs))
		Expect(q.DoNotFollow).To(Equal(p.DoNotFollow))
		Expect(q.Rejected).To(Equal(p.Rejected))
		Expect(q.ColumnRules).To(Equal(p.ColumnRules))
		Expect(q.Version).To(Equal(profileVersion))
		Expect(path + ".tmp").NotTo(BeAnExistingFile())
	})

	It("never contains a password", func() {
		p := NewProfile(ConnSettings{Host: "db", User: "robert", Password: "s3cret-pw"})
		p.Target = ConnSettings{Host: "db", Password: "other-pw"}
		path := filepath.Join(dir, "pw.json")
		Expect(p.Save(path)).To(Succeed())
		b, err := os.ReadFile(path)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(b)).NotTo(ContainSubstring("s3cret-pw"))
		Expect(string(b)).NotTo(ContainSubstring("other-pw"))
		Expect(string(b)).To(ContainSubstring(`"user": "robert"`))
	})

	It("is nothing (no error) when the file does not exist yet", func() {
		p, err := LoadProfile(filepath.Join(dir, "none.json"))
		Expect(err).NotTo(HaveOccurred())
		Expect(p).To(BeNil())
	})

	It("refuses a profile of a newer pgTestBuilder", func() {
		path := filepath.Join(dir, "new.json")
		Expect(os.WriteFile(path, []byte(`{"version": 99}`), 0o644)).To(Succeed())
		_, err := LoadProfile(path)
		Expect(err).To(MatchError(ContainSubstring("newer pgTestBuilder")))
	})

	It("fills in what an old or hand-made profile leaves out", func() {
		path := filepath.Join(dir, "old.json")
		Expect(os.WriteFile(path, []byte(`{"version": 1, "virtual_fks": [{"name": "v", "child": "a", "parent": "b"}]}`), 0o644)).To(Succeed())
		p, err := LoadProfile(path)
		Expect(err).NotTo(HaveOccurred())
		Expect(p.Tables).NotTo(BeNil())
		Expect(p.ColumnRules).NotTo(BeNil())
		Expect(p.VirtualFKs[0].Orphans).To(Equal(OrphansLeaveOut))
	})

	Describe("applied to the schema", func() {
		var c *Catalog
		var sugg map[string]Suggestion

		BeforeEach(func() {
			c = shopCatalog()
			sugg = Suggest(c, BuildGraph(c, nil))
		})

		It("keeps the user's choices and takes the suggestion for new tables", func() {
			p := NewProfile(ConnSettings{})
			p.Tables["customers"] = TableChoice{Class: ClassDriving, Percent: 5}
			p.Tables["addresses"] = TableChoice{Class: ClassParent}
			ch, notes := p.ApplyTo(c, sugg)
			Expect(ch["customers"]).To(Equal(&TableChoice{Class: ClassDriving, Percent: 5}))
			Expect(ch["addresses"].Class).To(Equal(ClassParent))
			Expect(ch["orders"].Class).To(Equal(ClassFollow))
			Expect(notes).To(ContainElement(`new table "orders": using the suggestion (Follow)`))
		})

		It("explains what no longer fits", func() {
			p := NewProfile(ConnSettings{})
			p.Tables["customers"] = TableChoice{Class: ClassDriving, Percent: 0}
			p.Tables["addresses"] = TableChoice{Class: "half"}
			p.Tables["invoices"] = TableChoice{Class: ClassFollow}
			p.ColumnRules["customers.fax"] = ColumnRule{Method: "fake_phone"}
			p.DoNotFollow = []string{"gone_fk"}
			ch, notes := p.ApplyTo(c, sugg)
			Expect(ch["customers"].Percent).To(Equal(defaultPercent))
			Expect(ch["addresses"].Class).To(Equal(sugg["addresses"].Class))
			Expect(notes).To(ContainElements(
				`table "customers": percentage 0 is not between 0 and 100, using 10`,
				`table "addresses": unknown class "half", using the suggestion`,
				`profile mentions table "invoices", which no longer exists`,
				"masking rule for customers.fax: the column no longer exists",
				`"do not follow" foreign key "gone_fk" no longer exists`,
			))
		})
	})
})
