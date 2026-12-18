package main

import (
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Superuser logins", func() {
	src := ConnSettings{Host: "10.0.200.110", Port: "5432", Database: "nibble", User: "postgres", Schema: "nibsec"}
	It("warns in the checks for a superuser only", func() {
		var cs Checks
		superuserCheck(&cs, "Source", "postgres", ServerInfo{Superuser: true})
		superuserCheck(&cs, "Target", "ptb", ServerInfo{})
		Expect(cs).To(HaveLen(1))
		Expect(cs[0].Level).To(Equal(CheckWarn))
		Expect(cs[0].Msg).To(ContainSubstring(`Source login "postgres" is a superuser`))
	})
	It("records the logins in the audit report", func() {
		tgt := src
		tgt.Schema = "ni_nibsec"
		Expect(loginsAudit(src, tgt, ServerInfo{Superuser: true}, ServerInfo{Superuser: true}, "robert")).To(
			Equal("source postgres (superuser, continued by robert), target postgres (superuser, continued by robert)"))
		tgt.User = "pgtestbuilder"
		s2 := src
		s2.User = "pgtestbuilder"
		Expect(loginsAudit(s2, tgt, ServerInfo{}, ServerInfo{}, "")).To(Equal("source pgtestbuilder, target pgtestbuilder (no superuser)"))
	})
	It("gives an example script with only the rights needed, for one server", func() {
		tgt := src
		tgt.Schema = "ni_nibsec"
		s := minimalLoginScript(src, tgt, true)
		Expect(s).To(ContainSubstring("CREATE ROLE pgtestbuilder LOGIN;"))
		Expect(s).To(ContainSubstring("GRANT CONNECT, TEMP ON DATABASE nibble TO pgtestbuilder;"))
		Expect(s).To(ContainSubstring("GRANT SELECT ON ALL TABLES IN SCHEMA nibsec TO pgtestbuilder;"))
		Expect(s).To(ContainSubstring("GRANT CREATE, TEMP ON DATABASE nibble TO pgtestbuilder;"))
		Expect(s).To(ContainSubstring("ALTER SCHEMA ni_nibsec OWNER TO pgtestbuilder;"))
		Expect(strings.Count(s, "CREATE ROLE")).To(Equal(1))
		for _, bad := range []string{"SUPERUSER", "CREATEROLE", "CREATEDB", "PASSWORD '", "INSERT", "UPDATE", "DELETE"} {
			Expect(s).NotTo(ContainSubstring(bad))
		}
	})
	It("creates the role on the target server too when it is another server", func() {
		tgt := ConnSettings{Host: "db2", Port: "5432", Database: "test", User: "postgres", Schema: "nibsec"}
		s := minimalLoginScript(src, tgt, false)
		Expect(strings.Count(s, "CREATE ROLE pgtestbuilder LOGIN;")).To(Equal(2))
		Expect(s).To(ContainSubstring("on the target server db2:5432, database test"))
		Expect(s).To(ContainSubstring("ALTER SCHEMA nibsec OWNER TO pgtestbuilder;"))
	})
	It("uses the default target names before the target is known", func() {
		Expect(minimalLoginScript(src, ConnSettings{}, true)).To(ContainSubstring("ALTER SCHEMA ni_nibsec OWNER TO pgtestbuilder;"))
	})
})
