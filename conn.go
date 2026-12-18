package main

import (
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"
)

// ConnSettings describes one PostgreSQL connection plus the schema we work on.
// Schema may list several schemas, separated by commas (a multi-schema source,
// or the matching target schemas in the same order).
// The password is never written to a profile (json:"-").
type ConnSettings struct {
	Host     string `json:"host"`
	Port     string `json:"port"`
	Database string `json:"database"`
	User     string `json:"user"`
	Password string `json:"-"`
	SSLMode  string `json:"sslmode"`
	Schema   string `json:"schema"`
	// 1.5.0 (SEC-005): certificate files, paths only. SSLRootCert is the CA that
	// signed the server's certificate (empty: the computer's trust store).
	SSLRootCert string `json:"sslrootcert,omitempty"`
	SSLCert     string `json:"sslcert,omitempty"`
	SSLKey      string `json:"sslkey,omitempty"`
}

func (c ConnSettings) URL() string {
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(c.User, c.Password),
		Host:   net.JoinHostPort(c.Host, c.Port),
		Path:   "/" + c.Database,
	}
	q := url.Values{}
	q.Set("sslmode", c.SSLMode)
	for k, v := range map[string]string{"sslrootcert": c.SSLRootCert, "sslcert": c.SSLCert, "sslkey": c.SSLKey} {
		if v = strings.TrimSpace(v); v != "" {
			q.Set(k, v)
		}
	}
	q.Set("application_name", "pgTestBuilder")
	q.Set("connect_timeout", "10")
	u.RawQuery = q.Encode()
	return u.String()
}

// String is safe to show and log: it has no password.
func (c ConnSettings) String() string {
	return fmt.Sprintf("%s@%s:%s/%s", c.User, c.Host, c.Port, c.Database)
}

func (c ConnSettings) IsSet() bool { return c.Host != "" && c.Database != "" }

// maxIdentLen is PostgreSQL's limit for names (NAMEDATALEN - 1).
const maxIdentLen = 63

// SchemaList returns the schema names of Schema (comma separated).
func (c ConnSettings) SchemaList() []string { return splitSchemas(c.Schema) }

func splitSchemas(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// joinSchemas writes a schema list the way Schema holds it.
func joinSchemas(list []string) string { return strings.Join(list, ", ") }

// normalizeSchemas sorts a source schema list and removes doubles, so the same
// set always gives the same profile.
func normalizeSchemas(s string) string {
	list := splitSchemas(s)
	sort.Strings(list)
	var out []string
	for i, n := range list {
		if i == 0 || n != list[i-1] {
			out = append(out, n)
		}
	}
	return joinSchemas(out)
}

// targetPrefix is put before a source schema name for the default target in
// the source database (nibsec_de -> ni_nibsec_de), for one or several schemas.
const targetPrefix = "ni_"

// defaultTargetSchema gives the default target name(s): ni_{source schema},
// for every schema of a set (nibent_hr -> ni_nibent_hr).
func defaultTargetSchema(source string) string {
	list := splitSchemas(source)
	if len(list) == 0 {
		return targetPrefix + strings.TrimSpace(source)
	}
	out := make([]string, len(list))
	for i, n := range list {
		out[i] = targetPrefix + n
	}
	return joinSchemas(out)
}

// sameDatabaseGuess compares host, port and database as typed. It is only a
// first guess for the default target names: the target check compares the
// servers themselves (ServerInfo.Fingerprint).
func sameDatabaseGuess(a, b ConnSettings) bool {
	host := func(h string) string {
		h = strings.ToLower(strings.TrimSpace(h))
		switch h {
		case "127.0.0.1", "::1", "":
			return "localhost"
		}
		return h
	}
	port := func(p string) string {
		if p = strings.TrimSpace(p); p == "" {
			return "5432"
		}
		return p
	}
	return host(a.Host) == host(b.Host) && port(a.Port) == port(b.Port) &&
		strings.TrimSpace(a.Database) == strings.TrimSpace(b.Database)
}

// targetDefault gives the default target schema names: in the source database
// they must differ from the source (ni_x for every schema);
// in another database the source names are kept.
func targetDefault(src, tgt ConnSettings) string {
	if sameDatabaseGuess(src, tgt) {
		return defaultTargetSchema(src.Schema)
	}
	return joinSchemas(src.SchemaList())
}

// fixNameClash replaces every target name that is a source schema name by its
// default, for a target in the source database.
func fixNameClash(srcs, tgts []string) []string {
	out := append([]string(nil), tgts...)
	for i, t := range out {
		if contains(srcs, t) && i < len(srcs) {
			out[i] = targetPrefix + srcs[i]
		}
	}
	return out
}

// schemaSetName is a short name for a set of schemas, for file names:
// nibent_core, nibent_fleet, nibent_hr -> nibent_core+fleet+hr.
func schemaSetName(list []string) string {
	if len(list) <= 1 {
		return strings.Join(list, "")
	}
	prefix := list[0]
	for _, n := range list[1:] {
		for !strings.HasPrefix(n, prefix) {
			prefix = prefix[:len(prefix)-1]
		}
	}
	switch {
	case prefix == list[0] && allHavePrefix(list[1:], prefix+"_"):
		prefix += "_" // ent_s, ent_s_fleet, ent_s_hr -> ent_s+fleet+hr
	case strings.LastIndexByte(prefix, '_') >= 0:
		prefix = prefix[:strings.LastIndexByte(prefix, '_')+1]
	default:
		prefix = ""
	}
	parts := []string{list[0]}
	for _, n := range list[1:] {
		parts = append(parts, strings.TrimPrefix(n, prefix))
	}
	return strings.Join(parts, "+")
}

func allHavePrefix(list []string, prefix string) bool {
	for _, n := range list {
		if !strings.HasPrefix(n, prefix) {
			return false
		}
	}
	return true
}
