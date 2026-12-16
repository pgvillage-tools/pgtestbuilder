package main

import (
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"pgTestBuilder/internal/mdhtml"
)

var _ = Describe("User manual (Help menu)", func() {
	It("has every page of the site in the program, and nothing broken in it", func() {
		src, site, err := manualSite()
		Expect(err).NotTo(HaveOccurred())
		Expect(site.Name).To(Equal("pgTestBuilder"))
		Expect(site.Pages()).NotTo(BeEmpty())
		Expect(mdhtml.CheckSite(src, site)).To(BeEmpty())
	})
	It("has the pages the Help menu opens", func() {
		_, site, _ := manualSite()
		var paths []string
		for _, p := range site.Pages() {
			paths = append(paths, p.Path)
		}
		Expect(paths).To(ContainElements(manualStart, manualMasking, manualCLI))
	})
	It("writes readable pages: no Markdown left over, links between pages to HTML pages", func() {
		src, site, _ := manualSite()
		dir := GinkgoT().TempDir()
		files, err := mdhtml.BuildSite(src, site, dir)
		Expect(err).NotTo(HaveOccurred())
		Expect(files).To(ContainElements("index.html", "usage/masking.html", "usage/cli.html", "assets/logo.png"))
		for _, f := range files {
			if !strings.HasSuffix(f, ".html") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f)))
			Expect(err).NotTo(HaveOccurred())
			page := string(data)
			Expect(page).NotTo(MatchRegexp(`<(p|li)>[^<]*\*\*`), f)
			Expect(page).NotTo(ContainSubstring("|---"), f)
			Expect(page).NotTo(MatchRegexp(`(?m)^<p>(- |#|!!!)`), f)
			Expect(page).NotTo(MatchRegexp(`href="[^"h#][^"]*\.md[#"]`), f)
		}
	})
	It("keeps the pages per version in the cache folder of the user", func() {
		dir, err := manualDir()
		if err != nil {
			Skip("no cache folder here: " + err.Error())
		}
		Expect(filepath.Base(dir)).To(MatchRegexp(`^manual-[A-Za-z0-9._-]+$`))
		Expect(filepath.Base(filepath.Dir(dir))).To(Equal("pgTestBuilder"))
	})
})
