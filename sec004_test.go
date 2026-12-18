package main

import (
	"os"
	"path/filepath"
	"runtime"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Shared profiles (SEC-004 light measures)", func() {
	It("records who saved the profile last, and when", func() {
		p := filepath.Join(GinkgoT().TempDir(), "profiles", "x.json")
		prof := &Profile{ColumnRules: map[string]ColumnRule{}}
		Expect(prof.Save(p)).To(Succeed())
		got, err := LoadProfile(p)
		Expect(err).NotTo(HaveOccurred())
		Expect(got.SavedBy).To(Equal(osUser()))
		Expect(got.SavedAt).NotTo(BeNil())
		Expect(got.SavedText()).To(HavePrefix(osUser() + ", "))
		Expect((&Profile{}).SavedText()).To(Equal(""))
	})
	It("warns when a profile is writable by everyone", func() {
		if runtime.GOOS == "windows" {
			Skip("rights are ACLs on Windows")
		}
		dir := GinkgoT().TempDir()
		p := filepath.Join(dir, "profiles", "x.json")
		Expect(os.MkdirAll(filepath.Dir(p), 0o700)).To(Succeed())
		Expect(os.WriteFile(p, []byte("{}"), 0o600)).To(Succeed())
		Expect(openToOthers(p)).To(Equal(""))
		Expect(os.Chmod(p, 0o660)).To(Succeed())
		Expect(openToOthers(p)).To(Equal("")) // same group as the folder
		Expect(os.Chmod(p, 0o666)).To(Succeed())
		Expect(openToOthers(p)).To(ContainSubstring("every user"))
	})
})
