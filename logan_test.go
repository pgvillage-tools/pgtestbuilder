package main

import (
	"path/filepath"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("The detailed log and its analyser", func() {
	It("writes a line per event: time, run, kind, object, duration, rows, text", func() {
		t := time.Date(2026, 12, 2, 13, 5, 7, 123_000_000, time.UTC)
		Expect(dlogLine(t, "calculate#1", "select", "Down, round 1: customers → orders", 1500*time.Millisecond, 300, "300 rows")).
			To(Equal("13:05:07.123\tcalculate#1\tselect\tDown, round 1: customers → orders\t1.5s\t300\t300 rows\n"))
	})

	It("puts further lines of a text on continuation lines and keeps tabs out", func() {
		l := dlogLine(time.Now(), "", "sql", "", -1, -1, "SELECT 1\n\tFROM x")
		Expect(l).To(HaveSuffix("\t-\tsql\t-\t-\t-\tSELECT 1\n    |     FROM x\n"))
	})

	It("writes durations that time.ParseDuration reads back", func() {
		for _, d := range []time.Duration{400 * time.Microsecond, 12300 * time.Microsecond, 1234 * time.Millisecond, 72345 * time.Millisecond} {
			back, err := time.ParseDuration(fmtDetailDur(d))
			Expect(err).NotTo(HaveOccurred())
			Expect(back).To(BeNumerically("~", d, time.Millisecond))
		}
	})

	Describe("a log of one Calculate and one Build", func() {
		var a *LogAnalysis

		BeforeEach(func() {
			path := filepath.Join(GinkgoT().TempDir(), "test.log")
			l, err := openDetailLog(path)
			Expect(err).NotTo(HaveOccurred())
			dlogCur.Store(l)
			DeferCleanup(l.Close)

			dlogStartInfo("Data folder: /tmp/x")
			dlogBeginRun("calculate")
			dlog("select", "Down, round 1: customers → orders", 1500*time.Millisecond, 300, "300 rows")
			dlog("select", "Up, round 1: orders → addresses", 500*time.Millisecond, 120, "120 rows")
			dlog("sql", "", 12*time.Millisecond, -1, "SELECT count(*) FROM sel_1")
			dlog("phase", "down", 1500*time.Millisecond, -1, "selection down")
			dlogEndRun("done", 2*time.Second, []PhaseTime{{"down", 1500 * time.Millisecond}, {"up", 500 * time.Millisecond}})

			dlogBeginRun("build")
			dlog("copy", "orders", 2*time.Second, 300, "300 rows, 41 kB")
			dlog("sql", "", 30*time.Millisecond, -1, "ALTER TABLE ONLY ni_shop.orders ADD CONSTRAINT orders_pkey PRIMARY KEY (id)")
			dlog("primary key", "orders_pkey", 30*time.Millisecond, -1, "")
			dlog("error", "", -1, -1, "ERROR: duplicate key\nKey (email)=(x) already exists.")
			dlogEndRun("failed", 3*time.Second, nil)
			l.Flush()

			a, err = AnalyseLogFile(path)
			Expect(err).NotTo(HaveOccurred())
		})

		It("finds the runs with their outcome and time", func() {
			Expect(a.RunNames()).To(Equal([]string{"calculate#1", "build#1"}))
			calc := a.Run("calculate#1")
			Expect(calc.Outcome).To(Equal("done"))
			Expect(calc.Total).To(Equal(2 * time.Second))
			Expect(a.Run("build#1").Outcome).To(Equal("failed"))
		})

		It("reads the start information and the header", func() {
			Expect(a.Header).To(ContainSubstring("detailed log"))
			Expect(a.Info).To(ContainElement("Data folder: /tmp/x"))
		})

		It("adds up the selection and the copy per table", func() {
			calc := a.Run("calculate#1")
			Expect(calc.Tables["orders"].Select.D).To(Equal(1500 * time.Millisecond))
			Expect(calc.Tables["orders"].SelRows).To(BeEquivalentTo(300))
			Expect(calc.Tables["addresses"].SelRows).To(BeEquivalentTo(120))
			build := a.Run("build#1")
			Expect(build.Tables["orders"].Rows).To(BeEquivalentTo(300))
			Expect(build.Tables["orders"].Keys.N).To(Equal(1)) // the primary key, from the statement before it
		})

		It("counts the SQL statements per kind", func() {
			total := 0
			for _, agg := range a.SQL {
				total += agg.N
			}
			Expect(total).To(Equal(2))
		})

		It("keeps an error with all its lines and the step before it", func() {
			Expect(a.Errors).To(HaveLen(1))
			Expect(a.Errors[0].Run).To(Equal("build#1"))
			Expect(a.Errors[0].Text).To(ContainSubstring("already exists"))
			Expect(a.Errors[0].Where).To(Equal("primary key orders_pkey"))
		})

		It("writes a report and compares two runs", func() {
			Expect(a.Markdown()).To(ContainSubstring("calculate#1"))
			Expect(CompareText(a.Run("calculate#1"), a.Run("build#1"))).NotTo(BeEmpty())
		})
	})

	It("says where the time went: phases with their share, slowest steps first", func() {
		s := whereTheTimeWent("calculate#1", "done", 4*time.Second, []PhaseTime{{"down", 3 * time.Second}},
			[]dlogEntry{{kind: "select", object: "a", d: time.Second}, {kind: "copy", object: "b", d: 2 * time.Second, rows: 10}})
		Expect(s).To(HavePrefix("=== Where the time went (calculate#1, done, 4s) ==="))
		Expect(s).To(ContainSubstring("75%"))
		Expect(strings.Index(s, "copy b")).To(BeNumerically("<", strings.Index(s, "select a")))
	})
})
