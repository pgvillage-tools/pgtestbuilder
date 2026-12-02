package nibbler

import (
	"image/color"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("The About animation", func() {
	It("draws every frame of the loop at the same size", func() {
		for f := 0; f <= int(Loop*30); f++ {
			b := Frame(float64(f)/30, color.Black).Bounds()
			Expect(b.Dx()).To(Equal(Width), "frame %d", f)
			Expect(b.Dy()).To(Equal(Height), "frame %d", f)
		}
	})

	It("starts with the whole byte", func() {
		Expect(at(0).eaten).To(Equal(0))
	})

	It("has eaten four bits after the meal, with a heart", func() {
		s := at(eatEnd + 0.1)
		Expect(s.eaten).To(Equal(4))
		Expect(s.heart).To(BeNumerically(">=", 0))
	})

	It("has the bits back at the end of the loop", func() {
		Expect(at(Loop - 0.01).fade).To(BeNumerically(">=", 0.99))
	})
})
