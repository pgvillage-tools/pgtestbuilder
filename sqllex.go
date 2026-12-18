package main

import (
	"fmt"
	"regexp"
	"strings"
)

// A small SQL lexer (1.5.0, BUG-003). Schema references in copied definitions
// (functions, views, triggers, rules, policies) used to be rewritten by plain
// text replacement: a literal 'nibble' in a body changed (IF v_app = 'nibble'
// changed the logic), comments changed, and dynamic SQL was not seen. Now the
// text is split into tokens first, so only real identifiers are rewritten.

type sqlTokKind int

const (
	tokOther   sqlTokKind = iota // punctuation, operators, numbers, whitespace
	tokSpace                     // whitespace
	tokIdent                     // plain identifier or key word (folded to lower case)
	tokQIdent                    // "quoted identifier"
	tokString                    // '…', E'…', U&'…', B'…', X'…'
	tokDollar                    // $tag$…$tag$ (a function body: lexed again as code)
	tokComment                   // -- … and /* … */ (nested)
)

type sqlTok struct {
	kind sqlTokKind
	text string // the token as written
	val  string // identifier name (folded / unquoted), string or dollar content
	line int    // 1-based line where the token starts
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

func isIdentChar(c byte) bool { return isIdentStart(c) || (c >= '0' && c <= '9') || c == '$' }

// lexSQL splits SQL into tokens; the texts of all tokens together are the input.
func lexSQL(s string) []sqlTok {
	var toks []sqlTok
	line := 1
	emit := func(k sqlTokKind, start, end int, val string) {
		text := s[start:end]
		toks = append(toks, sqlTok{kind: k, text: text, val: val, line: line})
		line += strings.Count(text, "\n")
	}
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			j := i
			for j < len(s) && strings.IndexByte(" \t\n\r\f", s[j]) >= 0 {
				j++
			}
			emit(tokSpace, i, j, "")
			i = j
		case c == '-' && i+1 < len(s) && s[i+1] == '-':
			j := strings.IndexByte(s[i:], '\n')
			if j < 0 {
				j = len(s) - i
			}
			emit(tokComment, i, i+j, "")
			i += j
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			depth, j := 0, i
			for j < len(s) {
				if strings.HasPrefix(s[j:], "/*") {
					depth++
					j += 2
				} else if strings.HasPrefix(s[j:], "*/") {
					depth--
					j += 2
					if depth == 0 {
						break
					}
				} else {
					j++
				}
			}
			emit(tokComment, i, j, "")
			i = j
		case c == '\'' || ((c == 'E' || c == 'e' || c == 'B' || c == 'b' || c == 'X' || c == 'x') && i+1 < len(s) && s[i+1] == '\'') ||
			((c == 'U' || c == 'u') && strings.HasPrefix(s[i+1:], "&'")):
			j := i
			escapes := c == 'E' || c == 'e'
			for s[j] != '\'' {
				j++
			}
			j++ // opening quote
			var val strings.Builder
			for j < len(s) {
				if escapes && s[j] == '\\' && j+1 < len(s) {
					val.WriteByte(s[j+1])
					j += 2
					continue
				}
				if s[j] == '\'' {
					if j+1 < len(s) && s[j+1] == '\'' {
						val.WriteByte('\'')
						j += 2
						continue
					}
					j++
					break
				}
				val.WriteByte(s[j])
				j++
			}
			emit(tokString, i, j, val.String())
			i = j
		case c == '"' || ((c == 'U' || c == 'u') && strings.HasPrefix(s[i+1:], "&\"")):
			j := strings.IndexByte(s[i:], '"') + i + 1
			var val strings.Builder
			for j < len(s) {
				if s[j] == '"' {
					if j+1 < len(s) && s[j+1] == '"' {
						val.WriteByte('"')
						j += 2
						continue
					}
					j++
					break
				}
				val.WriteByte(s[j])
				j++
			}
			emit(tokQIdent, i, j, val.String())
			i = j
		case c == '$' && dollarTag(s[i:]) != "":
			tag := dollarTag(s[i:])
			end := strings.Index(s[i+len(tag):], tag)
			if end < 0 {
				emit(tokDollar, i, len(s), s[i+len(tag):])
				i = len(s)
				break
			}
			body := s[i+len(tag) : i+len(tag)+end]
			emit(tokDollar, i, i+len(tag)+end+len(tag), body)
			i += len(tag) + end + len(tag)
		case isIdentStart(c):
			j := i
			for j < len(s) && isIdentChar(s[j]) {
				j++
			}
			emit(tokIdent, i, j, strings.ToLower(s[i:j]))
			i = j
		default:
			emit(tokOther, i, i+1, "")
			i++
		}
	}
	return toks
}

// dollarTag gives "$$" or "$tag$" at the start of s ("" = not a dollar quote;
// $1 is a parameter).
func dollarTag(s string) string {
	if len(s) < 2 || s[0] != '$' {
		return ""
	}
	if s[1] == '$' {
		return "$$"
	}
	if !isIdentStart(s[1]) {
		return ""
	}
	j := 1
	for j < len(s) && isIdentChar(s[j]) && s[j] != '$' {
		j++
	}
	if j < len(s) && s[j] == '$' {
		return s[:j+1]
	}
	return ""
}

// identName is the name an identifier token stands for ("" = not one).
func identName(t sqlTok) string {
	if t.kind == tokIdent || t.kind == tokQIdent {
		return t.val
	}
	return ""
}

// nextCode: the index of the next token that is not whitespace or a comment.
func nextCode(toks []sqlTok, i int) int {
	for i++; i < len(toks); i++ {
		if toks[i].kind != tokSpace && toks[i].kind != tokComment {
			return i
		}
	}
	return -1
}

func prevCode(toks []sqlTok, i int) int {
	for i--; i >= 0; i-- {
		if toks[i].kind != tokSpace && toks[i].kind != tokComment {
			return i
		}
	}
	return -1
}

// rewriteOpts: what rewriteSchemaSQL may change besides "src." identifiers.
type rewriteOpts struct {
	searchPath   bool // literals and names in SET search_path
	regnamespace bool // 'src'::regnamespace
	noIdents     bool // only the above, not "src." identifiers
}

// identText writes a schema name as an identifier (plain when it can be).
func identText(name string) string {
	if simpleIdent.MatchString(name) && !reservedWord[name] {
		return name
	}
	return quoteIdent(name)
}

// reservedWord: names that must stay quoted when used as an identifier.
var reservedWord = map[string]bool{"all": true, "and": true, "any": true, "as": true, "case": true, "check": true,
	"column": true, "constraint": true, "create": true, "default": true, "do": true, "else": true, "end": true, "for": true,
	"from": true, "grant": true, "group": true, "in": true, "into": true, "not": true, "null": true, "on": true, "or": true,
	"order": true, "select": true, "table": true, "then": true, "to": true, "union": true, "user": true, "when": true,
	"where": true, "with": true}

// rewriteSchemaSQL replaces references to schema src by tgt: an identifier src
// followed by "." (also inside function bodies), and with opts the names in SET
// search_path and 'src'::regnamespace. Literals elsewhere and comments stay.
// It gives the new text and the number of replacements.
func rewriteSchemaSQL(def, src, tgt string, opts rewriteOpts) (string, int) {
	toks := lexSQL(def)
	n := 0
	inPath := false // in the value list of SET search_path
	for i := range toks {
		t := &toks[i]
		switch t.kind {
		case tokDollar:
			// a function body (or a DO block): code again
			tag := t.text[:strings.IndexByte(t.text[1:], '$')+2]
			body, m := rewriteSchemaSQL(t.val, src, tgt, opts)
			if m > 0 && !strings.Contains(body, tag) {
				t.text = tag + body + tag
				n += m
			}
			continue
		case tokSpace, tokComment:
			continue
		}
		// SET search_path TO / = a, 'b', ...
		if t.kind == tokIdent && t.val == "search_path" {
			if p := prevCode(toks, i); p >= 0 && toks[p].kind == tokIdent && toks[p].val == "set" {
				if nx := nextCode(toks, i); nx >= 0 && (toks[nx].val == "to" || toks[nx].text == "=") {
					inPath = opts.searchPath
					continue
				}
			}
		}
		if inPath {
			switch {
			case t.kind == tokIdent && t.val == "to", t.text == "=", t.text == ",":
				continue
			case t.kind == tokString:
				if v, m := replacePathList(t.val, src, tgt); m > 0 {
					t.text = quoteLiteral(v)
					n += m
				}
				continue
			case (t.kind == tokIdent || t.kind == tokQIdent) && t.val == src:
				if nx := nextCode(toks, i); nx < 0 || toks[nx].text != "." {
					t.text = identText(tgt)
					n++
					continue
				}
			case t.kind == tokIdent || t.kind == tokQIdent:
				continue
			default:
				inPath = false
			}
		}
		// 'src'::regnamespace
		if opts.regnamespace && t.kind == tokString && (t.val == src || t.val == quoteIdent(src)) {
			if a := nextCode(toks, i); a >= 0 && toks[a].text == ":" {
				if b := nextCode(toks, a); b >= 0 && toks[b].text == ":" {
					if c := nextCode(toks, b); c >= 0 && toks[c].kind == tokIdent && toks[c].val == "regnamespace" {
						t.text = quoteLiteral(quoteIdent(tgt))
						n++
						continue
					}
				}
			}
		}
		// src.name
		if !opts.noIdents && identName(*t) == src && (t.kind == tokQIdent || t.val == src) {
			if nx := nextCode(toks, i); nx >= 0 && toks[nx].text == "." {
				if p := prevCode(toks, i); p >= 0 && toks[p].text == "." {
					continue // a.src.b: src is a table or column name here
				}
				t.text = identText(tgt)
				n++
			}
		}
	}
	if n == 0 {
		return def, 0
	}
	var b strings.Builder
	for _, t := range toks {
		b.WriteString(t.text)
	}
	return b.String(), n
}

// replacePathList replaces src in a search_path list written as one literal
// ("nibble, public").
func replacePathList(v, src, tgt string) (string, int) {
	parts := strings.Split(v, ",")
	n := 0
	for i, p := range parts {
		name := strings.TrimSpace(p)
		if name == src || name == quoteIdent(src) {
			parts[i] = strings.Replace(p, name, identText(tgt), 1)
			n++
		}
	}
	return strings.Join(parts, ","), n
}

// sourceMentions (leftover check) lists what in a copied definition still
// mentions a source schema after rewriting: identifiers and literals, also in
// function bodies; comments are left out. what names the object.
func sourceMentions(what, def string, srcs []string) []string {
	var out []string
	seen := map[string]bool{}
	var walk func(toks []sqlTok, base int)
	walk = func(toks []sqlTok, base int) {
		for _, t := range toks {
			line := base + t.line - 1
			switch t.kind {
			case tokDollar:
				walk(lexSQL(t.val), line)
			case tokIdent, tokQIdent:
				for _, s := range srcs {
					if t.val == s {
						add := fmt.Sprintf("%s: name still mentions source schema %s (line %d)", what, s, line)
						if !seen[add] {
							seen[add] = true
							out = append(out, add)
						}
					}
				}
			case tokString:
				for _, s := range srcs {
					if wordIn(t.val, s) {
						add := fmt.Sprintf("%s: string literal still mentions source schema %s (line %d)", what, s, line)
						if !seen[add] {
							seen[add] = true
							out = append(out, add)
						}
					}
				}
			}
		}
	}
	walk(lexSQL(def), 1)
	return out
}

// wordIn: name occurs in s as a whole word (case-insensitive).
func wordIn(s, name string) bool {
	re := regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_$])` + regexp.QuoteMeta(name) + `($|[^A-Za-z0-9_$])`)
	return re.MatchString(s)
}

// hasDynamicSQL: the code builds SQL at run time (EXECUTE of a string,
// format(), quote_ident(), dblink): a schema name in it cannot be rewritten.
func hasDynamicSQL(def string) bool {
	var walk func(toks []sqlTok) bool
	walk = func(toks []sqlTok) bool {
		for i, t := range toks {
			switch {
			case t.kind == tokDollar:
				if walk(lexSQL(t.val)) {
					return true
				}
			case t.kind == tokIdent && t.val == "execute":
				// EXECUTE FUNCTION / PROCEDURE in CREATE TRIGGER is not dynamic SQL
				if nx := nextCode(toks, i); nx >= 0 && toks[nx].kind == tokIdent && (toks[nx].val == "function" || toks[nx].val == "procedure") {
					continue
				}
				return true
			case t.kind == tokIdent && (t.val == "format" || t.val == "quote_ident" || t.val == "dblink" || t.val == "dblink_exec"):
				if nx := nextCode(toks, i); nx >= 0 && toks[nx].text == "(" {
					return true
				}
			}
		}
		return false
	}
	return walk(lexSQL(def))
}
