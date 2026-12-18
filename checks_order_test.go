package main

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("The checks window", func() {
	It("puts errors and warnings before the passed checks, each in their own order", func() {
		var cs Checks
		cs.add(CheckOK, "a")
		cs.add(CheckWarn, "w1")
		cs.add(CheckOK, "b")
		cs.add(CheckError, "e")
		cs.add(CheckWarn, "w2")
		var got []string
		for _, c := range cs.ProblemsFirst() {
			got = append(got, c.Msg)
		}
		Expect(got).To(Equal([]string{"e", "w1", "w2", "a", "b"}))
	})
})
