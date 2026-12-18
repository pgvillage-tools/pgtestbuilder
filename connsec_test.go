package main

import (
	"net/url"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Connection security (SEC-005)", func() {
	It("starts a new login at verify-full, localhost at prefer", func() {
		Expect(defaultSSLMode("10.0.200.110")).To(Equal("verify-full"))
		Expect(defaultSSLMode("db.nibble.nl")).To(Equal("verify-full"))
		for _, h := range []string{"localhost", "127.0.0.1", "::1", "", "/var/run/postgresql"} {
			Expect(defaultSSLMode(h)).To(Equal("prefer"), h)
		}
	})
	It("warns for every mode that does not verify a network server", func() {
		net := func(mode string) string { return sslWarning(ConnSettings{Host: "10.0.200.110", SSLMode: mode}) }
		Expect(net("verify-full")).To(Equal(""))
		Expect(net("verify-ca")).To(ContainSubstring("name not verified"))
		Expect(net("require")).To(ContainSubstring("not verified (sslmode require)"))
		Expect(net("prefer")).To(ContainSubstring("not verified (sslmode prefer)"))
		Expect(net("disable")).To(ContainSubstring("not encrypted"))
		Expect(net("")).To(ContainSubstring("sslmode prefer"))
		Expect(sslWarning(ConnSettings{Host: "localhost", SSLMode: "disable"})).To(Equal(""))
	})
	It("puts the certificate files in the connection URL, never a password in a profile", func() {
		c := ConnSettings{Host: "db", Port: "5432", Database: "nibble", User: "robert", Password: "secret", SSLMode: "verify-full",
			SSLRootCert: "/etc/ssl/nibble-ca.pem", SSLCert: "/home/r/c.pem", SSLKey: "/home/r/c.key"}
		u, err := url.Parse(c.URL())
		Expect(err).NotTo(HaveOccurred())
		q := u.Query()
		Expect(q.Get("sslmode")).To(Equal("verify-full"))
		Expect(q.Get("sslrootcert")).To(Equal("/etc/ssl/nibble-ca.pem"))
		Expect(q.Get("sslcert")).To(Equal("/home/r/c.pem"))
		Expect(q.Get("sslkey")).To(Equal("/home/r/c.key"))
		plain, _ := url.Parse(ConnSettings{Host: "db", Port: "5432", Database: "x", SSLMode: "prefer"}.URL())
		Expect(plain.Query().Has("sslrootcert")).To(BeFalse())
	})
	It("describes the connection for the checks and the audit report", func() {
		ok := ConnSecurity{Mode: "verify-full", Encrypted: true, TLSVersion: "TLSv1.3", Verified: true}
		Expect(ok.Text()).To(Equal("sslmode verify-full, encrypted (TLSv1.3), server identity verified"))
		weak := ConnSecurity{Mode: "prefer", Warning: sslWarning(ConnSettings{Host: "10.0.200.110", SSLMode: "prefer"})}
		Expect(weak.AuditText()).To(Equal("sslmode prefer, not encrypted, server identity not verified (chosen instead of verify-full)"))
		Expect(ok.AuditText()).To(Equal(ok.Text()))
		var cs Checks
		securityChecks(&cs, "Target connection:", weak)
		Expect(cs).To(HaveLen(1))
		Expect(cs[0].Level).To(Equal(CheckWarn))
		Expect(cs[0].Msg).To(Equal("Target connection: sslmode prefer, not encrypted, server identity not verified " +
			"(choose verify-full in the login form to have the server's identity checked)"))
	})
})
