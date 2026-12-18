package main

import (
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("SQL lexer and schema rewriting (BUG-003)", func() {
	join := func(toks []sqlTok) string {
		var b strings.Builder
		for _, t := range toks {
			b.WriteString(t.text)
		}
		return b.String()
	}
	kinds := func(s string) []sqlTokKind {
		var out []sqlTokKind
		for _, t := range lexSQL(s) {
			if t.kind != tokSpace {
				out = append(out, t.kind)
			}
		}
		return out
	}

	Describe("the lexer", func() {
		It("gives back the exact text", func() {
			for _, s := range []string{
				"SELECT 'it''s', E'a\\'b', $$x$$, $f$ $$ $f$, \"Q\"\"x\".y -- c\n/* a /* nested */ b */ z",
				"CREATE FUNCTION nibble.f() RETURNS int LANGUAGE sql AS $$ SELECT 1 $$",
				"U&'d\\0061t' U&\"d\\0061t\"",
			} {
				Expect(join(lexSQL(s))).To(Equal(s))
			}
		})
		It("knows literals, escape strings, dollar quotes, comments and quoted names", func() {
			Expect(kinds(`'a' E'b\'' $$c$$ $t$d$t$ -- e`)).To(Equal([]sqlTokKind{tokString, tokString, tokDollar, tokDollar, tokComment}))
			Expect(kinds(`/* a /* b */ c */ "X" y $1`)).To(Equal([]sqlTokKind{tokComment, tokQIdent, tokIdent, tokOther, tokOther}))
			toks := lexSQL(`E'a\'b'`)
			Expect(toks[0].val).To(Equal("a'b"))
			Expect(lexSQL(`"Ni""b"`)[0].val).To(Equal(`Ni"b`))
			Expect(lexSQL(`$x$ $$ inner $$ $x$`)[0].val).To(Equal(" $$ inner $$ "))
		})
		It("counts lines", func() {
			toks := lexSQL("a\nb\n\n'x'")
			Expect(toks[len(toks)-1].line).To(Equal(4))
		})
	})

	Describe("the rewriting", func() {
		fn := `CREATE OR REPLACE FUNCTION nibble.f(p text)
 RETURNS integer
 LANGUAGE plpgsql
 SET search_path TO 'nibble', 'public'
AS $function$
DECLARE v_app text := 'nibble'; -- nibble.customers in a comment
BEGIN
  IF v_app = 'nibble' THEN
    RETURN (SELECT count(*) FROM nibble.customers c WHERE c.nibble = p);
  END IF;
  PERFORM "nibble".log('x');
  RETURN 0;
END $function$`
		It("replaces identifiers before a dot, also in the body", func() {
			out, changed := rewriteSchema(fn, "nibble", "ni_nibble")
			Expect(changed).To(BeTrue())
			Expect(out).To(ContainSubstring("FUNCTION ni_nibble.f(p text)"))
			Expect(out).To(ContainSubstring("FROM ni_nibble.customers c"))
			Expect(out).To(ContainSubstring("PERFORM ni_nibble.log('x')"))
		})
		It("leaves literals in the body, comments and column names alone", func() {
			out, _ := rewriteSchema(fn, "nibble", "ni_nibble")
			Expect(out).To(ContainSubstring("v_app text := 'nibble';"))
			Expect(out).To(ContainSubstring("IF v_app = 'nibble' THEN"))
			Expect(out).To(ContainSubstring("-- nibble.customers in a comment"))
			Expect(out).To(ContainSubstring("c.nibble = p"))
		})
		It("rewrites SET search_path", func() {
			out, _ := rewriteSchema(fn, "nibble", "ni_nibble")
			Expect(out).To(ContainSubstring("SET search_path TO 'ni_nibble', 'public'"))
			o2, _ := rewriteSchema("CREATE FUNCTION nibble.g() RETURNS void LANGUAGE plpgsql AS $$ BEGIN SET search_path = nibble, public; END $$", "nibble", "ni_nibble")
			Expect(o2).To(ContainSubstring("SET search_path = ni_nibble, public"))
			o3, n := rewriteSchemaSQL("ALTER FUNCTION x SET search_path TO 'nibble, public'", "nibble", "t", rewriteOpts{searchPath: true})
			Expect(n).To(Equal(1))
			Expect(o3).To(ContainSubstring("'t, public'"))
		})
		It("rewrites 'src'::regnamespace only when asked", func() {
			sql := "SELECT 'nibble'::regnamespace, 'nibble' AS label, nibble.t.id FROM nibble.t"
			out, n := rewriteSchemaSQL(sql, "nibble", "ni_nibble", rewriteOpts{regnamespace: true, noIdents: true})
			Expect(n).To(Equal(1))
			Expect(out).To(Equal("SELECT '\"ni_nibble\"'::regnamespace, 'nibble' AS label, nibble.t.id FROM nibble.t"))
		})
		It("handles quoted schema names and keeps a name that needs quotes quoted", func() {
			out, n := replaceSchemaRefs(`SELECT * FROM "Nibble".t, nibble.u`, "Nibble", "ni_Nibble")
			Expect(n).To(Equal(1))
			Expect(out).To(Equal(`SELECT * FROM "ni_Nibble".t, nibble.u`))
			out, _ = replaceSchemaRefs(`SELECT * FROM src.t`, "src", "select")
			Expect(out).To(Equal(`SELECT * FROM "select".t`))
		})
	})

	Describe("after rewriting", func() {
		It("lists what still mentions the source schema", func() {
			out, _ := rewriteSchema(`CREATE FUNCTION nibble.f() RETURNS text LANGUAGE plpgsql AS $$
BEGIN
  -- nibble in a comment is fine
  RETURN 'copied from nibble';
END $$`, "nibble", "ni_nibble")
			m := sourceMentions("function ni_nibble.f()", out, []string{"nibble"})
			Expect(m).To(ConsistOf("function ni_nibble.f(): string literal still mentions source schema nibble (line 4)"))
			Expect(sourceMentions("view v", "CREATE VIEW ni.v AS SELECT 1 AS nibbles", []string{"nibble"})).To(BeEmpty())
		})
		It("finds dynamic SQL, not EXECUTE FUNCTION of a trigger", func() {
			Expect(hasDynamicSQL("CREATE FUNCTION f() RETURNS void LANGUAGE plpgsql AS $$ BEGIN EXECUTE 'TRUNCATE ' || v; END $$")).To(BeTrue())
			Expect(hasDynamicSQL("CREATE FUNCTION f() RETURNS text LANGUAGE sql AS $$ SELECT format('%I.%I', 'a', 'b') $$")).To(BeTrue())
			Expect(hasDynamicSQL("CREATE FUNCTION f() RETURNS void LANGUAGE plpgsql AS $$ BEGIN PERFORM dblink_exec('x'); END $$")).To(BeTrue())
			Expect(hasDynamicSQL("CREATE TRIGGER t BEFORE INSERT ON x.t FOR EACH ROW EXECUTE FUNCTION x.f()")).To(BeFalse())
			Expect(hasDynamicSQL("CREATE FUNCTION f() RETURNS int LANGUAGE sql AS $$ SELECT 1 $$")).To(BeFalse())
		})
	})
})
