package main

import (
	"fmt"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Release check and masking defaults (SEC-001, DATA-001, DATA-002)", func() {
	id := []string{"id"}
	catalog := func() *Catalog {
		return newTestCatalog([]*Table{
			ttable("customers", 1_000, id, tcol("id", "integer", true), tcol("email", "text", false),
				tcol("note", "text", false), tcol("country", "text", false)),
			ttable("logs", 100, id, tcol("id", "integer", true), tcol("email", "text", false)),
		}, nil)
	}
	all := func(string) bool { return true }
	check := func(cat *Catalog, prof *Profile, pol *MaskPolicy, copied func(string) bool) ReleaseCheck {
		cols := DetectColumns(cat, pol, nil)
		m, err := NewMasker(cat, cols, prof, pol, copied, "pg_temp")
		Expect(err).NotTo(HaveOccurred())
		return CheckRelease(releaseInput{cat: cat, masker: m, prof: prof, pol: pol, copied: copied})
	}
	saved := func(pol *MaskPolicy, rules map[string]ColumnRule) *Profile {
		now := time.Now()
		return &Profile{ColumnRules: rules, PolicyFingerprint: policyFingerprint(pol), DetectedAt: &now}
	}
	kinds := func(rc ReleaseCheck) []string {
		var out []string
		for _, p := range rc.Problems {
			out = append(out, p.Kind+" "+p.Column)
		}
		return out
	}

	Describe("the check, the same for the window and the command line", func() {
		It("passes when every sensitive-looking column has a working rule", func() {
			pol := testPolicy()
			rc := check(catalog(), saved(pol, map[string]ColumnRule{
				"customers.email": {Method: "fake_email"}, "logs.email": {Method: "fake_email"}, "customers.note": {Method: "lorem"},
			}), pol, all)
			Expect(rc.OK()).To(BeTrue(), strings.Join(rc.Lines(0), "\n"))
			Expect(rc.Audit("robert", "")).To(Equal("passed"))
		})
		It("finds columns without a rule and rules that cannot be applied", func() {
			pol := testPolicy()
			rc := check(catalog(), saved(pol, map[string]ColumnRule{
				"customers.email": {Method: "fake_iban_nonsense"}, "customers.note": {Method: "lorem"},
			}), pol, all)
			Expect(kinds(rc)).To(ConsistOf("not applied customers.email", "unmasked logs.email"))
			Expect(rc.Summary()).To(ContainElement("1 sensitive-looking column(s) without a rule"))
		})
		It("does not count a table that gets no rows", func() {
			pol := testPolicy()
			rc := check(catalog(), saved(pol, map[string]ColumnRule{"customers.email": {Method: "fake_email"}, "customers.note": {Method: "lorem"}}),
				pol, func(t string) bool { return t != "logs" })
			Expect(rc.OK()).To(BeTrue())
		})
		It("asks a reason for Keep; Keep with a reason is a decision, not a problem", func() {
			pol := testPolicy()
			rules := map[string]ColumnRule{"customers.email": {Method: "keep"}, "logs.email": {Method: "keep", Reason: "test addresses only"}, "customers.note": {Method: "lorem"}}
			rc := check(catalog(), saved(pol, rules), pol, all)
			Expect(kinds(rc)).To(ConsistOf("keep no reason customers.email"))
		})
		It("finds a changed policy, and a saved profile that does not record its policy", func() {
			pol := testPolicy()
			rules := map[string]ColumnRule{"customers.email": {Method: "fake_email"}, "logs.email": {Method: "fake_email"}, "customers.note": {Method: "lorem"}}
			prof := saved(pol, rules)
			prof.PolicyFingerprint = "0123456789ab"
			rc := check(catalog(), prof, pol, all)
			Expect(rc.HasKind(RelPolicy)).To(BeTrue())
			Expect(rc.Lines(0)[0]).To(ContainSubstring("0123456789ab → " + policyFingerprint(pol)))
			prof.PolicyFingerprint = ""
			Expect(check(catalog(), prof, pol, all).HasKind(RelPolicy)).To(BeTrue())
			// a profile started now in the window is made with this policy
			cols := DetectColumns(catalog(), pol, nil)
			m, _ := NewMasker(catalog(), cols, prof, pol, all, "pg_temp")
			Expect(CheckRelease(releaseInput{cat: catalog(), masker: m, prof: prof, pol: pol, copied: all, newProfile: true}).OK()).To(BeTrue())
		})
		It("only warns when Detect never ran (outside strict mode)", func() {
			pol := testPolicy()
			prof := saved(pol, map[string]ColumnRule{"customers.email": {Method: "fake_email"}, "logs.email": {Method: "fake_email"}, "customers.note": {Method: "lorem"}})
			prof.DetectedAt = nil
			rc := check(catalog(), prof, pol, all)
			Expect(rc.OK()).To(BeTrue())
			Expect(rc.Warnings).To(ContainElement(ContainSubstring("Detect has never been run")))
		})
		It("records who built anyway, and why", func() {
			rc := ReleaseCheck{Problems: []ReleaseProblem{{Kind: RelUnmasked, Column: "a.b", Text: "a.b (email): no rule, copied unmasked"}}}
			Expect(rc.Audit("robert", "test data from the demo database")).To(Equal(
				"1 problem(s), built anyway by robert (test data from the demo database): a.b (email): no rule, copied unmasked"))
		})
		It("lists at most a number of lines per kind", func() {
			rc := ReleaseCheck{}
			for i := 0; i < 15; i++ {
				rc.Problems = append(rc.Problems, ReleaseProblem{Kind: RelUnclassified, Text: fmt.Sprintf("t.c%02d: no decision", i)})
			}
			lines := rc.Lines(10)
			Expect(lines).To(HaveLen(11))
			Expect(lines[10]).To(Equal("... and 5 more column(s) without an explicit decision (strict privacy mode)"))
		})
	})

	Describe("strict privacy mode", func() {
		strict := func() *MaskPolicy {
			p := testPolicy()
			p.StrictPrivacy = true
			return p
		}
		decided := map[string]ColumnRule{
			"customers.email": {Method: "fake_email"}, "logs.email": {Method: "fake_email"}, "customers.note": {Method: "lorem"},
			"customers.id": {Method: "not_sensitive"}, "customers.country": {Method: "not_sensitive"}, "logs.id": {Method: "not_sensitive"},
		}
		withColumns := func(p *Profile) *Profile {
			p.DetectedColumns = detectedColumns(catalog())
			return p
		}
		It("passes when every copied column has an explicit decision and Detect is up to date", func() {
			pol := strict()
			rc := check(catalog(), withColumns(saved(pol, decided)), pol, all)
			Expect(rc.OK()).To(BeTrue(), strings.Join(rc.Lines(0), "\n"))
			Expect(rc.Audit("", "")).To(Equal("passed (strict privacy mode)"))
		})
		It("wants a decision for every copied column, keys too", func() {
			pol := strict()
			rules := map[string]ColumnRule{"customers.email": {Method: "fake_email"}, "logs.email": {Method: "fake_email"}, "customers.note": {Method: "lorem"}}
			rc := check(catalog(), withColumns(saved(pol, rules)), pol, all)
			Expect(kinds(rc)).To(ConsistOf("unclassified customers.id", "unclassified customers.country", "unclassified logs.id"))
		})
		It("counts a sensitive-looking column without a rule once (Robert's test, 2026-12-21)", func() {
			pol := strict()
			rules := map[string]ColumnRule{}
			for k, v := range decided {
				rules[k] = v
			}
			delete(rules, "logs.email")
			rc := check(catalog(), withColumns(saved(pol, rules)), pol, all)
			Expect(kinds(rc)).To(ConsistOf("unmasked logs.email"))
		})
		It("wants Detect, and sees columns added or changed since", func() {
			pol := strict()
			prof := saved(pol, decided)
			prof.DetectedAt = nil
			Expect(check(catalog(), prof, pol, all).HasKind(RelDetectNever)).To(BeTrue())
			prof = withColumns(saved(pol, decided))
			delete(prof.DetectedColumns, "customers.country")
			prof.DetectedColumns["logs.email"] = "character varying(80)"
			Expect(kinds(check(catalog(), prof, pol, all))).To(ConsistOf("detect changed customers.country", "detect changed logs.email"))
			prof.DetectedColumns = nil // a Detect from before 1.5.0
			Expect(check(catalog(), prof, pol, all).Lines(0)).To(ContainElement(ContainSubstring("run Detect again")))
			rc := check(catalog(), prof, pol, all)
			Expect(rc.Summary()).To(Equal([]string{"Detect must run again: the last one did not record the columns (strict privacy mode)"}))
			Expect(rc.Advice()).To(Equal("Run Detect in the window and save the profile"))
			prof = withColumns(saved(pol, decided))
			delete(prof.DetectedColumns, "customers.country")
			Expect(check(catalog(), prof, pol, all).Advice()).To(Equal(
				"Run Detect in the window, then decide about the columns (a method, Keep with a reason, or Not sensitive) and save the profile"))
		})
		It("wants a reason for partial masking", func() {
			pol := strict()
			rules := map[string]ColumnRule{}
			for k, v := range decided {
				rules[k] = v
			}
			rules["customers.note"] = ColumnRule{Method: "scrub"}
			rc := check(catalog(), withColumns(saved(pol, rules)), pol, all)
			Expect(kinds(rc)).To(ConsistOf("partial customers.note"))
			rules["customers.note"] = ColumnRule{Method: "scrub", Reason: "only mails in these notes"}
			Expect(check(catalog(), withColumns(saved(pol, rules)), pol, all).OK()).To(BeTrue())
		})
		It("marks low-share hits as possibly sensitive, only in strict mode", func() {
			vals := make([]string, 100)
			for i := range vals {
				vals[i] = fmt.Sprintf("plain text %d", i)
			}
			for i := 0; i < 10; i++ {
				vals[i] = fmt.Sprintf("person%d@example.nl", i)
			}
			cat := newTestCatalog([]*Table{ttable("t", 100, id, tcol("id", "integer", true), tcol("misc", "character varying(80)", false))}, nil)
			normal := DetectColumns(cat, testPolicy(), nil)
			ApplySamples(normal, map[string][]string{"t.misc": vals}, testPolicy())
			Expect(normal["t.misc"].Category).To(Equal(""))
			pol := strict()
			cols := DetectColumns(cat, pol, nil)
			ApplySamples(cols, map[string][]string{"t.misc": vals}, pol)
			Expect(cols["t.misc"].Category).To(Equal("email"))
			Expect(cols["t.misc"].Reasons[0]).To(Equal("possibly email: 10 of 100 sampled values (10%) look like email, below the policy's 30%"))
			// below the floor (2 values) it stays unmarked
			for i := 2; i < 10; i++ {
				vals[i] = "plain"
			}
			cols = DetectColumns(cat, pol, nil)
			ApplySamples(cols, map[string][]string{"t.misc": vals}, pol)
			Expect(cols["t.misc"].Category).To(Equal(""))
		})
	})

	Describe("partial masking and the defaults (DATA-002)", func() {
		It("replaces free text and JSON completely by default", func() {
			pol := testPolicy()
			Expect(pol.Categories["free_text"].Method).To(Equal("lorem"))
			Expect(pol.Categories["json_pii"].Method).To(Equal("json"))
			allow, ok := jsonAllowList(pol.Categories["json_pii"].Options)
			Expect(ok).To(BeTrue())
			Expect(allow).To(BeEmpty())
		})
		It("calls scrub and JSON without an allowlist partial", func() {
			Expect(partialMasking("scrub", nil)).To(BeTrue())
			Expect(partialMasking("json", nil)).To(BeTrue())
			Expect(partialMasking("json", map[string]any{"paths": map[string]any{"$.a": "fake_email"}})).To(BeTrue())
			Expect(partialMasking("json", map[string]any{"allow": []any{}})).To(BeFalse())
			Expect(partialMasking("lorem", nil)).To(BeFalse())
		})
		It("reports partially masked columns as such", func() {
			pol := testPolicy()
			cat := catalog()
			prof := saved(pol, map[string]ColumnRule{"customers.email": {Method: "fake_email"}, "logs.email": {Method: "fake_email"}, "customers.note": {Method: "scrub"}})
			m, _ := NewMasker(cat, DetectColumns(cat, pol, nil), prof, pol, all, "pg_temp")
			Expect(m.PartialCount()).To(Equal(1))
			mc := m.Lookup("customers.note")
			Expect(mc.Status).To(Equal(MaskMasked))
			Expect(mc.Partial).To(BeTrue())
			Expect(mc.Note).To(HavePrefix("partially masked: pattern replacement only"))
		})
		It("builds the allowlist SQL with the keys of a path kept apart", func() {
			allow, ok := jsonAllowList(map[string]any{"allow": []any{"contact.country", "$.id", "$"}})
			Expect(ok).To(BeTrue())
			Expect(allow).To(Equal([]string{"$", "$.contact.country", "$.id"}))
			Expect(jsonAllowSQL(allow)).To(Equal("ARRAY['', 'contact' || chr(31) || 'country', 'id']::text[]"))
			Expect(jsonAllowSQL(nil)).To(Equal("'{}'::text[]"))
			Expect(effectiveOptions("json", map[string]any{"allow": []any{}}, "json", "jsonb", false)).To(Equal(
				map[string]any{"allowlist": "none (every value replaced)"}))
		})
		It("reads the allowlist lines of the method window", func() {
			got, err := parseAllowPaths("$.id\n contact.country \n# note\n\n$")
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(Equal([]string{"$.id", "$.contact.country", "$"}))
			// a Paths line would keep the path unmasked: refused
			_, err = parseAllowPaths("$.contact.country\n$.contact.email = fake_email")
			Expect(err).To(MatchError(ContainSubstring("line 2")))
		})
		It("recognises medical, personnel and financial free text by name", func() {
			cat := newTestCatalog([]*Table{ttable("hr", 10, id, tcol("id", "integer", true),
				tcol("diagnose", "text", false), tcol("functioneringsgesprek", "text", false), tcol("loonbeslag", "text", false),
				tcol("sick_leave", "text", false), tcol("diagnosed_at", "date", false))}, nil)
			cols := DetectColumns(cat, testPolicy(), nil)
			for _, c := range []string{"diagnose", "functioneringsgesprek", "loonbeslag", "sick_leave"} {
				Expect(cols["hr."+c].Category).To(Equal("free_text"), c)
			}
			Expect(cols["hr.diagnosed_at"].Category).To(Equal(""))
		})
	})

	Describe("Set method and Detect", func() {
		It("gives the DBA's reason, and can leave columns with a rule alone", func() {
			cat := catalog()
			cols := DetectColumns(cat, testPolicy(), nil)
			list := []*ColInfo{cols["customers.id"], cols["customers.email"], cols["customers.country"]}
			rules := map[string]ColumnRule{"customers.email": {Method: "fake_email"}}
			plan := planSetMethodWith(testPolicy(), list, rules, "not_sensitive", false, "reference data", true)
			Expect(plan.changed).To(ConsistOf("customers.id", "customers.country"))
			Expect(plan.kept).To(Equal(1))
			Expect(plan.set["customers.id"].Reason).To(Equal("reference data"))
		})
		It("samples at random over the whole table, and reads text up to the policy's length", func() {
			cat := catalog()
			small := SampleSQL(cat, cat.Tables["customers"], []string{"email"}, 1000, 0)
			Expect(small).NotTo(ContainSubstring("TABLESAMPLE"))
			Expect(small).To(ContainSubstring("left(\"email\"::text, 4000)"))
			big := ttable("big", 50_000, id, tcol("id", "integer", true), tcol("email", "text", false))
			Expect(SampleSQL(cat, big, []string{"email"}, 1000, 500)).To(And(
				ContainSubstring("TABLESAMPLE BERNOULLI (4)"), ContainSubstring("left(\"email\"::text, 500)"), HaveSuffix("LIMIT 1000")))
			huge := ttable("huge", 10_000_000, id, tcol("email", "text", false))
			Expect(SampleSQL(cat, huge, []string{"email"}, 1000, 0)).To(ContainSubstring("TABLESAMPLE SYSTEM (0.02)"))
			unknown := ttable("unknown", 0, id, tcol("email", "text", false))
			unknown.RowsKnown = false
			Expect(SampleSQL(cat, unknown, []string{"email"}, 1000, 0)).NotTo(ContainSubstring("TABLESAMPLE"))
		})
	})
})
