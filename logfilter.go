package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// What the logs may hold (1.5.0, DATA-003). A normal Log, the run log, the
// detailed log and the audit report never hold data values:
//   - a database error keeps SQLSTATE, severity, message, the names of schema,
//     table, column and constraint, and the position; Detail and Where are left
//     out (they can hold values: "Key (email)=(a@b.nl) already exists", a COPY
//     line); in a class 22 message (data exception) quoted values become "…";
//   - SQL of objects copied from the source (functions, views, triggers, rules,
//     policies) is shortened to its first line: their bodies can hold literals,
//     e.g. a connection string with a password. pgTestBuilder's own SQL stays in
//     full: it holds no data (parameters are only counted).
// Diagnostic logging (a separate file, only for the user) keeps everything.

// class22 finds a data-exception message as pgx writes it in an error text.
var class22 = regexp.MustCompile(`(?:ERROR|FATAL|PANIC|WARNING): [^\n]*?\(SQLSTATE 22[0-9A-Z]{3}\)`)

// quotedValue: "…", \"…\" (inside JSON) and '…'.
var quotedValue = regexp.MustCompile(`\\"(?:[^"\\]|\\[^"])*\\"|"[^"\n]*"|'[^'\n]*'`)

// redactValues replaces the quoted values in data-exception messages.
func redactValues(s string) string {
	if !strings.Contains(s, "SQLSTATE 22") {
		return s
	}
	return class22.ReplaceAllStringFunc(s, func(m string) string {
		return quotedValue.ReplaceAllStringFunc(m, func(q string) string {
			if strings.HasPrefix(q, `\"`) {
				return `\"…\"`
			}
			return string(q[0]) + "…" + string(q[0])
		})
	})
}

// dbErrorText gives a database error for the detailed log: without Detail and
// Where unless full (diagnostic logging).
func dbErrorText(err error, full bool) string {
	var pe *pgconn.PgError
	if !errors.As(err, &pe) {
		if full {
			return err.Error()
		}
		return redactValues(err.Error())
	}
	msg := pe.Message
	if !full && strings.HasPrefix(pe.Code, "22") {
		msg = quotedValue.ReplaceAllStringFunc(msg, func(q string) string { return string(q[0]) + "…" + string(q[0]) })
	}
	s := fmt.Sprintf("%s %s: %s", pe.Severity, pe.Code, msg)
	add := func(name, v string) {
		if v != "" {
			s += "\n" + name + ": " + v
		}
	}
	if full {
		add("detail", pe.Detail)
	} else if pe.Detail != "" || pe.Where != "" {
		s += "\n(detail withheld: may contain data values; diagnostic logging shows it)"
	}
	add("hint", pe.Hint)
	if pe.Position > 0 {
		add("position", fmt.Sprint(pe.Position))
	}
	if full {
		add("where", pe.Where)
	}
	add("schema", pe.SchemaName)
	add("table", pe.TableName)
	add("column", pe.ColumnName)
	add("constraint", pe.ConstraintName)
	return s
}

// copiedObjectSQL: statements that carry a body copied from the source.
var copiedObjectSQL = regexp.MustCompile(`(?is)^\s*(?:--[^\n]*\n\s*)*(?:CREATE\s+(?:OR\s+REPLACE\s+)?(?:FUNCTION|PROCEDURE|AGGREGATE|(?:MATERIALIZED\s+|RECURSIVE\s+)?VIEW|(?:CONSTRAINT\s+)?TRIGGER|EVENT\s+TRIGGER|RULE|POLICY)|DO\s)`)

// shortenSQL shortens SQL of copied objects to the first line and the size.
func shortenSQL(sql string) string {
	if !copiedObjectSQL.MatchString(sql) {
		return sql
	}
	lines := strings.Split(strings.TrimSpace(sql), "\n")
	first := ""
	for _, l := range lines {
		if t := strings.TrimSpace(l); t != "" && !strings.HasPrefix(t, "--") {
			first = t
			break
		}
	}
	if len(first) > 200 {
		first = first[:200] + "…"
	}
	if len(lines) <= 1 && len(first) == len(strings.TrimSpace(sql)) {
		return sql // nothing to leave out
	}
	return fmt.Sprintf("%s\n(body %s not logged: may contain literals; diagnostic logging shows it)", first, fmtBytes(int64(len(sql))))
}

// detailLine: the error fields a diagnostic log has and a normal one leaves out.
var detailLine = regexp.MustCompile(`(?m)^([ \t>*|-]*)(detail|where): .*$`)

// filterReportText makes text from any log fit for a report: Detail and Where
// lines withheld, quoted values in data-exception messages replaced.
func filterReportText(s string) string {
	s = detailLine.ReplaceAllString(s, "${1}(${2} withheld: may contain data values)")
	return redactValues(s)
}
