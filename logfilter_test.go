package main

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("No data values in the logs (DATA-003)", func() {
	uniq := &pgconn.PgError{Severity: "ERROR", Code: "23505", Message: `duplicate key value violates unique constraint "persons_email_key"`,
		Detail: "Key (email)=(jan@nibble.nl) already exists.", Where: "COPY persons, line 3", SchemaName: "ni_nibsec",
		TableName: "persons", ConstraintName: "persons_email_key"}
	bad := &pgconn.PgError{Severity: "ERROR", Code: "22P02", Message: `invalid input syntax for type integer: "06-12345678"`}

	It("leaves Detail and Where out of a database error, keeps the names", func() {
		s := dbErrorText(uniq, false)
		Expect(s).NotTo(ContainSubstring("jan@nibble.nl"))
		Expect(s).NotTo(ContainSubstring("line 3"))
		Expect(s).To(ContainSubstring("23505"))
		Expect(s).To(ContainSubstring("persons_email_key"))
		Expect(s).To(ContainSubstring("table: persons"))
		Expect(s).To(ContainSubstring("detail withheld"))
	})
	It("keeps everything in diagnostic logging", func() {
		s := dbErrorText(uniq, true)
		Expect(s).To(ContainSubstring("jan@nibble.nl"))
		Expect(s).To(ContainSubstring("COPY persons, line 3"))
	})
	It("replaces the value in a class 22 message", func() {
		Expect(dbErrorText(bad, false)).NotTo(ContainSubstring("06-12345678"))
		line := "Build failed: " + bad.Error()
		Expect(line).To(ContainSubstring("06-12345678"))
		r := redactValues(line)
		Expect(r).NotTo(ContainSubstring("06-12345678"))
		Expect(r).To(ContainSubstring(`"…"`))
		Expect(r).To(ContainSubstring("SQLSTATE 22P02"))
		// inside JSON (escaped quotes)
		Expect(redactValues(`"x": "ERROR: invalid input syntax for type integer: \"0612\" (SQLSTATE 22P02)"`)).NotTo(ContainSubstring("0612"))
	})
	It("leaves other messages alone", func() {
		s := `ERROR: relation "persons" does not exist (SQLSTATE 42P01)`
		Expect(redactValues(s)).To(Equal(s))
		Expect(redactValues(uniq.Error())).To(Equal(uniq.Error()))
	})
	It("shortens the SQL of copied objects, not pgTestBuilder's own SQL", func() {
		fn := "CREATE OR REPLACE FUNCTION ni.f() RETURNS void LANGUAGE plpgsql AS $$\nBEGIN\n  PERFORM dblink_connect('password=geheim');\nEND $$"
		s := shortenSQL(fn)
		Expect(s).NotTo(ContainSubstring("geheim"))
		Expect(s).To(HavePrefix("CREATE OR REPLACE FUNCTION ni.f()"))
		Expect(s).To(ContainSubstring("not logged"))
		Expect(shortenSQL("CREATE VIEW ni.v AS\nSELECT 'x' AS a")).NotTo(ContainSubstring("'x'"))
		own := "INSERT INTO ni.persons SELECT * FROM nibsec.persons WHERE id = ANY($1)"
		Expect(shortenSQL(own)).To(Equal(own))
		Expect(shortenSQL("CREATE TABLE ni.t (id int)")).To(Equal("CREATE TABLE ni.t (id int)"))
	})
	It("withholds detail and where lines in an analysis report", func() {
		s := filterReportText("error 23505\ndetail: Key (email)=(jan@nibble.nl) already exists.\nwhere: COPY persons")
		Expect(s).NotTo(ContainSubstring("jan@nibble.nl"))
		Expect(s).To(ContainSubstring("detail withheld"))
	})
	It("writes a diagnostic log only for the user, with a warning on top", func() {
		p := filepath.Join(GinkgoT().TempDir(), "x_DIAGNOSTIC.log")
		l, err := openDiagnosticLog(p)
		Expect(err).NotTo(HaveOccurred())
		Expect(l.Close()).To(Succeed())
		fi, err := os.Stat(p)
		Expect(err).NotTo(HaveOccurred())
		Expect(fi.Mode().Perm()).To(Equal(os.FileMode(0o600)))
		b, _ := os.ReadFile(p)
		Expect(strings.SplitN(string(b), "\n", 2)[0]).To(Equal("# DIAGNOSTIC: may contain data values; do not share"))
	})
	It("filters the detailed log, not the diagnostic log", func() {
		dir := GinkgoT().TempDir()
		for _, diag := range []bool{false, true} {
			p := filepath.Join(dir, "a.log")
			if diag {
				p = filepath.Join(dir, "b_DIAGNOSTIC.log")
			}
			l, err := openLogFile(p, diag)
			Expect(err).NotTo(HaveOccurred())
			dlogCur.Store(l)
			dlog("error", "", -1, -1, "Build: "+bad.Error())
			dlogCur.Store(nil)
			Expect(l.Close()).To(Succeed())
			b, _ := os.ReadFile(p)
			Expect(strings.Contains(string(b), "06-12345678")).To(Equal(diag))
		}
	})
})
