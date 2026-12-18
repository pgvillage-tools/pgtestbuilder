package main

import (
	"fmt"
	"strings"
)

// Superuser logins (1.5.0, Robert 2026-12-18). A superuser can read and change
// everything on the server, also outside the schemas pgTestBuilder works on: a
// mistake (a wrong target name, a copied function that writes elsewhere) then
// has no limit. pgTestBuilder warns, the DBA may continue (the decision is
// recorded), and an example script shows a login with only the rights needed.

const exampleRole = "pgtestbuilder"

// superuserCheck adds the warning line to the checks.
func superuserCheck(cs *Checks, what, user string, info ServerInfo) {
	if info.Superuser {
		cs.add(CheckWarn, "%s login %q is a superuser", what, user)
	}
}

// loginsAudit is the "Logins" row of the audit report.
func loginsAudit(src, tgt ConnSettings, srcInfo, tgtInfo ServerInfo, continuedBy string) string {
	one := func(what string, c ConnSettings, info ServerInfo) string {
		if !info.Superuser {
			return fmt.Sprintf("%s %s", what, c.User)
		}
		s := fmt.Sprintf("%s %s (superuser", what, c.User)
		if continuedBy != "" {
			s += ", continued by " + continuedBy
		}
		return s + ")"
	}
	s := one("source", src, srcInfo) + ", " + one("target", tgt, tgtInfo)
	if !srcInfo.Superuser && !tgtInfo.Superuser {
		s += " (no superuser)"
	}
	return s
}

// minimalLoginScript is an example script for a login with only the rights
// pgTestBuilder needs, filled in with the current databases and schemas. One
// login for source and target: the target objects get the source login as
// owner, so the same role name on both servers keeps that simple (no role
// membership needed, on PostgreSQL 15 as on 16 and newer). tgt may be unset
// (only the source known yet); sameServer: source and target are one server.
func minimalLoginScript(src, tgt ConnSettings, sameServer bool) string {
	r := exampleRole
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	w("-- pgTestBuilder: example of a login with only the rights pgTestBuilder needs")
	w("-- (instead of a superuser). Run it as a superuser or the owner of the objects,")
	w("-- with psql; review it first. It holds no password: set one with \\password.")
	w("--")
	w("-- One login for source and target: the objects in the target get the source")
	w("-- login as owner, so the same role name on both servers keeps this simple.")
	w("-- It may read the source schema(s), and create and drop only what it owns.")
	w("")
	w("-- ================= on the source server %s:%s, database %s", src.Host, src.Port, src.Database)
	w("CREATE ROLE %s LOGIN;", r)
	w("\\password %s", r)
	w("")
	w("-- connect, and create temporary tables: needed to select the rows")
	w("GRANT CONNECT, TEMP ON DATABASE %s TO %s;", identText(src.Database), r)
	for _, s := range src.SchemaList() {
		q := identText(s)
		w("")
		w("-- read schema %s: tables, views and sequences (only SELECT)", s)
		w("GRANT USAGE ON SCHEMA %s TO %s;", q, r)
		w("GRANT SELECT ON ALL TABLES IN SCHEMA %s TO %s;", q, r)
		w("GRANT SELECT ON ALL SEQUENCES IN SCHEMA %s TO %s;", q, r)
		w("-- tables created later: replace <table owner> by the role that creates them")
		w("ALTER DEFAULT PRIVILEGES FOR ROLE <table owner> IN SCHEMA %s GRANT SELECT ON TABLES TO %s;", q, r)
		w("ALTER DEFAULT PRIVILEGES FOR ROLE <table owner> IN SCHEMA %s GRANT SELECT ON SEQUENCES TO %s;", q, r)
	}
	w("")
	w("-- optional: lets pgTestBuilder identify the server (cluster identifier); without it")
	w("-- source and target count as possibly the same database")
	w("GRANT EXECUTE ON FUNCTION pg_control_system() TO %s;", r)

	tgtDB := tgt.Database
	if tgtDB == "" {
		tgtDB = src.Database
	}
	w("")
	if sameServer || !tgt.IsSet() {
		w("-- ================= target: on the same server, database %s", tgtDB)
		if tgt.IsSet() && tgtDB != src.Database {
			w("GRANT CONNECT ON DATABASE %s TO %s;", identText(tgtDB), r)
		}
	} else {
		w("-- ================= on the target server %s:%s, database %s", tgt.Host, tgt.Port, tgtDB)
		w("-- the same role name as on the source: it becomes the owner of the copied objects")
		w("CREATE ROLE %s LOGIN;", r)
		w("\\password %s", r)
		w("GRANT EXECUTE ON FUNCTION pg_control_system() TO %s;  -- optional, as above", r)
		w("GRANT CONNECT ON DATABASE %s TO %s;", identText(tgtDB), r)
	}
	w("")
	w("-- create the target schema(s), and temporary tables for the masking functions")
	w("GRANT CREATE, TEMP ON DATABASE %s TO %s;", identText(tgtDB), r)
	tgts := tgt.SchemaList()
	if len(tgts) == 0 {
		tgts = splitSchemas(defaultTargetSchema(src.Schema))
	}
	w("")
	w("-- a target schema that already exists: the login must own it to drop and rebuild it")
	for _, t := range tgts {
		w("ALTER SCHEMA %s OWNER TO %s;", identText(t), r)
	}
	w("")
	w("-- Then log in to pgTestBuilder as %s for both source and target. It is not a", r)
	w("-- superuser, may not create roles or databases, and cannot change the source tables.")
	return b.String()
}
