package main

import (
	"context"
	"fmt"
	"strings"
)

// Connection security (1.5.0, SEC-005). New logins to a network host start at
// sslmode verify-full (encrypted, and the server's certificate and name are
// checked); localhost starts at prefer. Another mode is allowed, as the DBA's
// choice, but it is never silent: a ⚠ line in the checks, the Log and the audit
// report. The CA certificate (sslrootcert; without it the computer's trust
// store) and a client certificate and key are paths only, saved in the profile.

// sslModes in the login form, from weakest to strongest.
var sslModes = []string{"disable", "prefer", "require", "verify-ca", "verify-full"}

// isLocalHost: the database runs on this computer (or a Unix socket).
func isLocalHost(h string) bool {
	h = strings.ToLower(strings.TrimSpace(h))
	return h == "" || h == "localhost" || h == "127.0.0.1" || h == "::1" || strings.HasPrefix(h, "/")
}

// defaultSSLMode is the mode a new login starts with.
func defaultSSLMode(host string) string {
	if isLocalHost(host) {
		return "prefer"
	}
	return "verify-full"
}

// sslVerified: the mode checks the server's certificate.
func sslVerified(mode string) bool { return mode == "verify-ca" || mode == "verify-full" }

// sslWarning says what a mode leaves open for a network host ("" = fine).
func sslWarning(c ConnSettings) string {
	mode := c.SSLMode
	if mode == "" {
		mode = "prefer" // libpq's default
	}
	if isLocalHost(c.Host) {
		return ""
	}
	switch mode {
	case "verify-full":
		return ""
	case "verify-ca":
		return "server name not verified (sslmode verify-ca): the certificate is checked, not that it belongs to " + c.Host
	case "require":
		return "connection not verified (sslmode require): encrypted, but the server's identity is not checked"
	case "disable":
		return "connection not encrypted (sslmode disable): passwords and data travel readable over the network"
	default:
		return "connection not verified (sslmode " + mode + "): maybe not encrypted, and the server's identity is not checked"
	}
}

// ConnSecurity is what the server says about the own session.
type ConnSecurity struct {
	Mode       string
	Encrypted  bool
	TLSVersion string
	Verified   bool // the client checked the server's certificate (verify-ca or verify-full)
	Warning    string
}

// connSecurity asks pg_stat_ssl about the own session (PostgreSQL 9.5 and newer).
func connSecurity(ctx context.Context, q queryRower, c ConnSettings) ConnSecurity {
	s := ConnSecurity{Mode: c.SSLMode, Warning: sslWarning(c)}
	if s.Mode == "" {
		s.Mode = "prefer"
	}
	var version *string
	if err := q.QueryRow(ctx, `SELECT ssl, version FROM pg_stat_ssl WHERE pid = pg_backend_pid()`).Scan(&s.Encrypted, &version); err == nil && version != nil {
		s.TLSVersion = *version
	}
	s.Verified = s.Encrypted && sslVerified(s.Mode)
	return s
}

// Text: "sslmode verify-full, encrypted (TLSv1.3), server identity verified".
func (s ConnSecurity) Text() string {
	if s.Mode == "" {
		return ""
	}
	enc := "not encrypted"
	if s.Encrypted {
		enc = "encrypted"
		if s.TLSVersion != "" {
			enc += " (" + s.TLSVersion + ")"
		}
	}
	ver := "server identity not verified"
	if s.Verified {
		ver = "server identity verified"
		if s.Mode == "verify-ca" {
			ver = "server certificate verified (name not checked)"
		}
	}
	return fmt.Sprintf("sslmode %s, %s, %s", s.Mode, enc, ver)
}

// sslAdvice: what to choose instead, for a mode that does not verify the server.
func sslAdvice(mode string) string {
	if mode == "verify-ca" {
		return "verify-full also checks that the certificate belongs to this host"
	}
	return "choose verify-full in the login form to have the server's identity checked"
}

// securityChecks adds the connection line to the checks.
func securityChecks(cs *Checks, what string, s ConnSecurity) {
	if s.Warning != "" {
		cs.add(CheckWarn, "%s %s (%s)", what, s.Text(), sslAdvice(s.Mode))
		return
	}
	cs.add(CheckOK, "%s %s", what, s.Text())
}

// AuditText: the connection for the audit report; a mode below verify-full is
// marked as the DBA's choice.
func (s ConnSecurity) AuditText() string {
	t := s.Text()
	if t != "" && s.Warning != "" {
		t += " (chosen instead of verify-full)"
	}
	return t
}
