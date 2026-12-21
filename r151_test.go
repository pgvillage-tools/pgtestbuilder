package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("1.5.1 changes", func() {
	It("lists the definitions pgTestBuilder changed in the audit report", func() {
		a := &MaskAudit{DefinitionChanges: []string{"view fk_graph: the schema reference 'nibsec'::regnamespace now points to the target schema"}}
		_, secs, _ := a.mdSections()
		Expect(secs["definition_review"]).To(ContainSubstring("## Definitions to review (0)"))
		Expect(secs["definition_review"]).To(ContainSubstring("**Changed by pgTestBuilder (1):**"))
		Expect(secs["definition_review"]).To(ContainSubstring("- view fk_graph: the schema reference"))
		Expect(a.Text()).To(ContainSubstring("Changed by pgTestBuilder (1):\n  view fk_graph"))
		Expect((&MaskAudit{}).Text()).NotTo(ContainSubstring("Changed by pgTestBuilder"))
	})

	It("shows JSON values in full in the Masking preview, other values on one line", func() {
		long := `{"contact": {"email": "noah.peters2@private.example", "phone": "06-35123456"}, "language": "nl", "newsletter": true, "x": "` +
			strings.Repeat("a", 150) + `"}`
		res := []PreviewColumn{
			{ID: "customer_contacts.details", Method: "json", Pairs: [][2]string{{long, "masked"}}},
			{ID: "customers.name", Method: "fake_last_name", Pairs: [][2]string{{strings.Repeat("b", 100), "Jansen"}}},
		}
		t := maskPreviewText(res, func(c PreviewColumn) string { return c.Method })
		Expect(t).To(ContainSubstring(`    before: {"contact": {"email": "noah.peters2@private.example"`))
		Expect(t).To(ContainSubstring("    after:  masked\n"))
		Expect(t).NotTo(ContainSubstring(`"language…`))
		Expect(strings.ReplaceAll(strings.ReplaceAll(t, "\n            ", ""), "\n", "")).To(ContainSubstring(long))
		for _, l := range strings.Split(t, "\n") {
			Expect(len([]rune(l))).To(BeNumerically("<=", 12+previewJSONLine+70), l)
		}
		Expect(t).To(ContainSubstring(strings.Repeat("b", 69) + "…  →  Jansen"))
		Expect(t).NotTo(ContainSubstring(`"ne\n`)) // no break inside a word
		t = maskPreviewText([]PreviewColumn{{ID: "t.j", Method: "json", Pairs: [][2]string{{"", "{}"}}}}, func(PreviewColumn) string { return "" })
		Expect(t).To(ContainSubstring("    before: \n    after:  {}\n"))
		words := strings.Repeat(`"language": "nl", `, 20)
		t = maskPreviewText([]PreviewColumn{{ID: "t.j", Method: "json", Pairs: [][2]string{{words, "x"}}}}, func(PreviewColumn) string { return "" })
		for _, l := range strings.Split(t, "\n") {
			if strings.HasPrefix(l, "            ") || strings.HasPrefix(l, "    before: ") {
				Expect(l).To(HaveSuffix(" "), l) // every line ends after a space
			}
		}
		huge := strings.Repeat("c", previewJSONMax+5)
		t = maskPreviewText([]PreviewColumn{{ID: "t.j", Method: "json", Pairs: [][2]string{{huge, "x"}}}}, func(PreviewColumn) string { return "" })
		Expect(t).To(ContainSubstring("… (5 more characters)"))
	})

	It("knows which JSON paths Detect saw, and which allowlist paths it did not", func() {
		docs := []string{
			`{"contact": {"email": "a@b.example", "phone": "06-1"}, "language": "nl", "tags": [{"k": "x"}]}`,
			`{"contact": {"email": "c@d.example"}, "newsletter": true}`, `not json`, ``,
		}
		seen := jsonSeenPaths(docs)
		Expect(seen).To(Equal([]string{"$.contact", "$.contact.email", "$.contact.phone", "$.language", "$.newsletter", "$.tags", "$.tags.k"}))
		miss, checked := jsonUnseen([]string{"$.language", "contact.email", "$.contact", "$", "$.contact.country"}, seen)
		Expect(checked).To(BeTrue())
		Expect(miss).To(Equal([]string{"$.contact.country"}))
		_, checked = jsonUnseen([]string{"$.x"}, nil)
		Expect(checked).To(BeFalse()) // no Detect since 1.5.1: not checked
		var many []string
		for i := 0; i < jsonSeenMax+10; i++ {
			many = append(many, fmt.Sprintf(`{"k%d": 1}`, i))
		}
		cut := jsonSeenPaths(many)
		Expect(cut).To(HaveLen(jsonSeenMax + 1))
		Expect(cut[jsonSeenMax]).To(Equal("…"))
		_, checked = jsonUnseen([]string{"$.zzz"}, cut)
		Expect(checked).To(BeFalse())
	})
	It("keeps the JSON paths of Detect in the profile", func() {
		p := filepath.Join(GinkgoT().TempDir(), "x.json")
		prof := &Profile{ColumnRules: map[string]ColumnRule{}, JSONSeen: map[string][]string{"t.j": {"$.a", "$.a.b"}}}
		Expect(prof.Save(p)).To(Succeed())
		got, err := LoadProfile(p)
		Expect(err).NotTo(HaveOccurred())
		Expect(got.JSONSeen).To(Equal(map[string][]string{"t.j": {"$.a", "$.a.b"}}))
	})

	It("warns when the data folder or a subfolder is open to other users", func() {
		if runtime.GOOS == "windows" {
			Skip("rights on Windows are ACLs")
		}
		dir := GinkgoT().TempDir()
		for _, sub := range []string{"profiles", "audit", "logs"} {
			Expect(os.Mkdir(filepath.Join(dir, sub), 0o770)).To(Succeed())
			Expect(os.Chmod(filepath.Join(dir, sub), 0o770)).To(Succeed())
		}
		Expect(os.Chmod(dir, 0o770)).To(Succeed())
		w, fix := dataFolderWarning(dir, true)
		Expect(w + fix).To(BeEmpty())
		Expect(dataFolderOpen(dir, false)).To(HaveLen(4)) // a personal folder: 770 is too wide
		Expect(os.Chmod(filepath.Join(dir, "audit"), 0o775)).To(Succeed())
		Expect(os.Chmod(filepath.Join(dir, "profiles"), 0o755)).To(Succeed())
		w, fix = dataFolderWarning(dir, true)
		Expect(w).To(ContainSubstring("profiles (0755), audit (0775) can be read by other users of this computer (outside the group)"))
		Expect(fix).To(HaveSuffix("chmod 770 . profiles audit logs && find profiles audit logs -type f -exec chmod 660 {} +"))
		Expect(fix).NotTo(ContainSubstring("policies")) // missing folders are left out of the command
		Expect(dataFolderOpen(filepath.Join(dir, "nope"), true)).To(BeEmpty())
	})

	It("marks warnings and errors in the run log of the command line", func() {
		Expect(Check{Level: CheckWarn, Msg: "x"}.Mark()).To(Equal("⚠ "))
		Expect(Check{Level: CheckError}.Mark()).To(Equal("✗ "))
		Expect(Check{Level: CheckOK}.Mark()).To(BeEmpty())
	})

	It("does not take project names like \"Nova 12\" for Dutch license plates", func() {
		for _, v := range []string{"Nova 12", "Nova 99", "NOVA 12", "Delta 7", "Atlas 1234"} {
			Expect(isLicensePlateNL(v)).To(BeFalse(), v)
		}
		for _, v := range []string{"XX-99-99", "99-XXX-9", "AB-12-CD", "1-ABC-23", "ab1234", "GB 12 34", "NO-VA-12"} {
			Expect(isLicensePlateNL(v)).To(BeTrue(), v)
		}
	})
})
