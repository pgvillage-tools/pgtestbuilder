package main

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// The Ginkgo suite of pgTestBuilder's main package: go test ./... runs it, or
// ginkgo -r -v for the readable output of all packages. The specs are in
// package main, so they reach the logic directly; they need no database and no
// screen (the catalog is built in memory, see testkit_test.go).
func TestPgTestBuilder(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "pgTestBuilder")
}
