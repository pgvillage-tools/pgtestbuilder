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

func (cs Checks) String() string {
	var b strings.Builder
	for _, c := range cs {
		b.WriteString([]string{"✓  ", "⚠  ", "✗  "}[c.Level] + c.Msg + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// ServerInfo identifies a server and database. Fingerprint is the same for two
// connections to the same database (server start time + database oid).
type ServerInfo struct {
	VersionNum  int
	Version     string
	Product     string // version() up to " on ", e.g. "PostgreSQL 18.6" or a fork's own text
	Database    string
	Fingerprint string
	Superuser   bool
}

// TargetState describes what the target schema looks like now.
type TargetState struct {
	SchemaExists bool
	Objects      int  // tables, views, sequences, ... in the target schema(s)
	SameDatabase bool // the target is the source database
	NameClash    bool // ... and a target schema name is a source schema name
}
