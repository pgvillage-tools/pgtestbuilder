package main

import (
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Safe file names (DATA-004)", func() {
	It("keeps safe names as they are", func() {
		Expect(safeFileName("ni_nibsec_20261218_121304")).To(Equal("ni_nibsec_20261218_121304"))
		Expect(safeFileName("localhost_5432_postgres_nibent_core+fleet+hr")).To(Equal("localhost_5432_postgres_nibent_core+fleet+hr"))
	})
	It("replaces slashes, backslashes, colons and dot-dot", func() {
		for _, n := range []string{"../../tmp/x", `..\..\Windows\x`, "a/b", "c:x", "a..b"} {
			s := safeFileName(n)
			Expect(s).NotTo(ContainSubstring("/"))
			Expect(s).NotTo(ContainSubstring(`\`))
			Expect(s).NotTo(ContainSubstring(":"))
			Expect(s).NotTo(ContainSubstring(".."))
			Expect(s).NotTo(HavePrefix("."))
		}
	})
	It("drops a leading dot, limits the length and avoids Windows reserved names", func() {
		Expect(safeFileName(".hidden")).To(Equal("hidden"))
		Expect(safeFileName("-Test-_20261221_091535")).To(Equal("_Test-_20261221_091535"))
		Expect(safeFileName("../Test Ä_20261221")).NotTo(HavePrefix("-"))
		Expect(safeFileName("--rf")).To(Equal("_rf"))
		Expect(len(safeFileName(strings.Repeat("a", 400)))).To(Equal(150))
		Expect(safeFileName("CON")).To(Equal("_CON"))
		Expect(safeFileName("nul.txt")).To(Equal("_nul.txt"))
		Expect(safeFileName("console")).To(Equal("console"))
		Expect(safeFileName("")).To(Equal("_"))
		Expect(safeFileName("...")).To(Equal("_"))
	})
	It("keeps a joined name inside the folder", func() {
		dir := GinkgoT().TempDir()
		p, err := safeJoin(dir, "../../etc/passwd")
		Expect(err).NotTo(HaveOccurred())
		Expect(filepath.Dir(p)).To(Equal(dir))
		Expect(insideDir(dir, filepath.Join(dir, "..", "x"))).To(HaveOccurred())
	})
	It("refuses to write through a symbolic link", func() {
		dir := GinkgoT().TempDir()
		target := filepath.Join(GinkgoT().TempDir(), "elsewhere")
		link := filepath.Join(dir, "report.md")
		Expect(os.Symlink(target, link)).To(Succeed())
		_, err := safeJoin(dir, "report.md")
		Expect(err).To(MatchError(ContainSubstring("symbolic link")))
		Expect(writeDataFile(link, []byte("x"))).To(MatchError(ContainSubstring("symbolic link")))
		_, statErr := os.Stat(target)
		Expect(os.IsNotExist(statErr)).To(BeTrue())
		_, _, err = createUnique(filepath.Join(dir, "report"), ".md", 0o600)
		Expect(err).To(MatchError(ContainSubstring("symbolic link")))
	})
	It("creates new data files for the user or the group only", func() {
		old := dataShared
		defer func() { dataShared = old }()
		dataShared = false
		Expect(dataFilePerm()).To(Equal(os.FileMode(0o600)))
		dataShared = true
		Expect(dataFilePerm()).To(Equal(os.FileMode(0o660)))
	})
})
