package nibbler

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// The Ginkgo suite of package nibbler (as in QNibbler): go test ./... runs it,
// or ginkgo -r -v for the readable output.
func TestNibbler(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "nibbler")
}
