package main

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Tables without rows, the same in the window and on the command line (BUG-004)", func() {
	It("leaves Ignore and Structure only tables out of masking and the release check", func() {
		id := []string{"id"}
		cat := newTestCatalog([]*Table{
			ttable("customers", 1_000, id, tcol("id", "integer", true), tcol("email", "text", false)),
			ttable("old_customers", 100, id, tcol("id", "integer", true), tcol("email", "text", false)),
			ttable("archive", 100, id, tcol("id", "integer", true), tcol("email", "text", false)),
		}, nil)
		choices := map[string]*TableChoice{
			"customers": {Class: ClassFull}, "old_customers": {Class: ClassIgnore}, "archive": {Class: ClassStructure},
		}
		Expect(tableCopiesRows(choices, "customers")).To(BeTrue())
		Expect(tableCopiesRows(choices, "old_customers")).To(BeFalse())
		Expect(tableCopiesRows(choices, "archive")).To(BeFalse())
		Expect(tableCopiesRows(choices, "not_chosen")).To(BeTrue())

		pol := testPolicy()
		now := time.Now()
		prof := &Profile{ColumnRules: map[string]ColumnRule{"customers.email": {Method: "fake_email"}},
			PolicyFingerprint: policyFingerprint(pol), DetectedAt: &now}
		cols := DetectColumns(cat, pol, nil)
		copied := func(t string) bool { return tableCopiesRows(choices, t) }
		gui := &appUI{choices: choices} // the window's function
		Expect(gui.tableGetsNoRows("archive")).To(BeTrue())
		Expect(gui.tableGetsNoRows("customers")).To(BeFalse())
		m, err := NewMasker(cat, cols, prof, pol, copied, "pg_temp")
		Expect(err).NotTo(HaveOccurred())
		rc := CheckRelease(releaseInput{cat: cat, masker: m, prof: prof, pol: pol, copied: copied})
		Expect(rc.OK()).To(BeTrue(), "%v", rc.Lines(0))
	})
})
