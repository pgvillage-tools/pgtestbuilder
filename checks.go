package main

import (
	"fmt"
	"strings"
)

// ---------------------------------------------------------------- checks

type CheckLevel int

const (
	CheckOK CheckLevel = iota
	CheckWarn
	CheckError
)

type Check struct {
	Level CheckLevel
	Msg   string
}

type Checks []Check

func (cs *Checks) add(l CheckLevel, format string, args ...any) {
	*cs = append(*cs, Check{l, fmt.Sprintf(format, args...)})
}

func (cs Checks) HasError() bool   { return cs.count(CheckError) > 0 }
func (cs Checks) HasWarning() bool { return cs.count(CheckWarn) > 0 }

func (cs Checks) count(l CheckLevel) int {
	n := 0
	for _, c := range cs {
		if c.Level == l {
			n++
		}
	}
	return n
}

// Mark (1.5.1) is "⚠ " for a warning, "✗ " for an error and "" for a passed
// check: for the run log of the command line, where the window shows its marks.
func (c Check) Mark() string { return []string{"", "⚠ ", "✗ "}[c.Level] }

func (cs Checks) String() string {
	var b strings.Builder
	for _, c := range cs {
		b.WriteString([]string{"✓  ", "⚠  ", "✗  "}[c.Level] + c.Msg + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// ServerInfo identifies a server and database (targetguard.go): the cluster's
// system_identifier and the database OID are the same for every connection to
// the same database, also after a restart or a failover to a standby.
type ServerInfo struct {
	VersionNum  int
	Version     string
	Product     string // version() up to " on ", e.g. "PostgreSQL 18.6" or a fork's own text
	Database    string
	SystemID    string // pg_control_system().system_identifier; "" when the login may not read it
	DatabaseOID int64
	Environment string // the database's pgtestbuilder.environment setting ("" = not labelled)
	Superuser   bool
	Security    ConnSecurity // 1.5.0: sslmode, encryption, server identity verified (not part of the identity)
}

// TargetState describes what the target schema looks like now.
type TargetState struct {
	SchemaExists bool
	Objects      int      // tables, views, sequences, ... in the target schema(s)
	SameDatabase bool     // the target is the source database
	MaybeSame    bool     // the clusters cannot be identified: treated as the same database
	NameClash    bool     // ... and a target schema name is a source schema name
	External     []string // objects in other schemas that DROP SCHEMA ... CASCADE would remove
}
