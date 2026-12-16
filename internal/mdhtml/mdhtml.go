// Package mdhtml turns the Markdown of the documentation (docs/*.md, the same pages as
// the documentation site) into readable, self-contained HTML pages: the Nibble look of
// the reports, light and dark mode, a table of contents and print layout. Nothing on
// a page comes from the internet.
//
// Started as QNibbler's internal/mdhtml; this version also reads nested lists, note
// boxes (!!! note "Title"), images and links between pages (x.md#id becomes
// x.html#id), and gives headings the ids MkDocs gives them, so the links written for
// the site work in the pages too.
//
// It reads the Markdown that the documentation uses, no more: headings (# to ######),
// paragraphs, lists with - * or 1. (nested by indenting), tables, fenced code blocks,
// a line of ---, note boxes and, inside text, **bold**, *italic*, `code`,
// [links](url) and ![images](src). Anything else is shown as ordinary text. Only the
// Go standard library is used.
package mdhtml

import (
	"fmt"
	"html"
	"regexp"
	"strings"
)

// Heading is a heading of the page, with the id it can be jumped to by
// (page.html#id).
type Heading struct {
	Level int
	Text  string // plain text, without Markdown
	ID    string
}

// accents: letters with an accent and the letter without it, as MkDocs keeps them
// (Unicode NFKD, then ASCII only).
var accents = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ä", "a", "ã", "a", "å", "a",
	"é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i",
	"ó", "o", "ò", "o", "ô", "o", "ö", "o", "õ", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u",
	"ý", "y", "ÿ", "y", "ç", "c", "ñ", "n",
)

var (
	reSlugDrop = regexp.MustCompile(`[^\w\s-]`)
	reSlugSep  = regexp.MustCompile(`[-\s]+`)
)

// Slug gives the id of a heading as MkDocs makes it: accents dropped, everything but
// letters, digits, _, - and spaces left out, lower case, and every run of spaces and
// dashes one dash. "5. Locale in layers" → "5-locale-in-layers".
func Slug(s string) string {
	s = accents.Replace(strings.ToLower(s))
	var b strings.Builder
	for _, r := range s {
		if r < 128 {
			b.WriteRune(r)
		}
	}
	s = strings.TrimSpace(reSlugDrop.ReplaceAllString(b.String(), ""))
	return strings.Trim(reSlugSep.ReplaceAllString(s, "-"), "-")
}

var (
	reHeading = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)
	reBullet  = regexp.MustCompile(`^([-*])\s+(.*)$`)
	reNumber  = regexp.MustCompile(`^(\d+[.)])\s+(.*)$`)
	reRule    = regexp.MustCompile(`^(-{3,}|\*{3,}|_{3,})\s*$`)
	reTableSp = regexp.MustCompile(`^\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)*\|?\s*$`)
	reAdmon   = regexp.MustCompile(`^(?:!!!|\?\?\?\+?)\s+([\w-]+)(?:\s+"([^"]*)")?\s*$`)
	reBold    = regexp.MustCompile(`\*\*(.+?)\*\*`)
	reItalic  = regexp.MustCompile(`\*([^*\s](?:[^*]*[^*\s])?)\*`)
	reImage   = regexp.MustCompile(`!\[([^\]]*)\]\(([^)\s]+)\)(?:\{([^}]*)\})?`)
	reLink    = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
	reWidth   = regexp.MustCompile(`width=(?:&#34;)?(\d+)`)
)

// Render turns Markdown into the HTML of the page body, and lists its headings.
func Render(md string) (string, []Heading) {
	r := &renderer{ids: map[string]int{}}
	r.out.WriteString(r.blocks(strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")))
	return r.out.String(), r.heads
}

type renderer struct {
	out   strings.Builder
	heads []Heading
	ids   map[string]int
}

func indent(line string) int {
	n := 0
	for _, c := range line {
		switch c {
		case ' ':
			n++
		case '\t':
			n += 4
		default:
			return n
		}
	}
	return n
}

// dedent takes n columns of indenting off a line (less when it has less).
func dedent(line string, n int) string {
	for n > 0 && line != "" {
		switch line[0] {
		case ' ':
			n--
		case '\t':
			n -= 4
		default:
			return line
		}
		line = line[1:]
	}
	return line
}

// marker tells whether a line starts a list item: its kind (ul, ol), the column of
// the marker, the text after it and the column where that text starts.
func marker(line string) (kind string, col int, text string, content int) {
	col = indent(line)
	trim := strings.TrimSpace(line)
	if m := reBullet.FindStringSubmatch(trim); m != nil && !reRule.MatchString(trim) {
		return "ul", col, m[2], col + len(trim) - len(strings.TrimLeft(trim[len(m[1]):], " ")) // "- " → 2
	}
	if m := reNumber.FindStringSubmatch(trim); m != nil {
		return "ol", col, m[2], col + len(trim) - len(strings.TrimLeft(trim[len(m[1]):], " "))
	}
	return "", col, "", 0
}

// startsBlock tells whether a line starts something other than a paragraph.
func startsBlock(trim string) bool {
	k, _, _, _ := marker(trim)
	return k != "" || strings.HasPrefix(trim, "```") || strings.HasPrefix(trim, "|") ||
		reHeading.MatchString(trim) || reRule.MatchString(trim) || reAdmon.MatchString(trim)
}

// blocks renders lines that are at the same level (the page, a list item, a note box).
func (r *renderer) blocks(lines []string) string {
	var out strings.Builder
	var para []string
	flush := func() {
		if para != nil {
			fmt.Fprintf(&out, "<p>%s</p>\n", Inline(strings.Join(para, " ")))
			para = nil
		}
	}
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trim := strings.TrimSpace(line)
		switch {
		case trim == "":
			flush()
		case strings.HasPrefix(trim, "```"):
			flush()
			ind := indent(line)
			var code []string
			for i++; i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), "```"); i++ {
				code = append(code, dedent(lines[i], ind))
			}
			fmt.Fprintf(&out, "<pre><code>%s</code></pre>\n", html.EscapeString(strings.Join(code, "\n")))
		case reHeading.MatchString(trim):
			flush()
			m := reHeading.FindStringSubmatch(trim)
			out.WriteString(r.heading(len(m[1]), m[2]))
		case reRule.MatchString(trim):
			flush()
			out.WriteString("<hr>\n")
		case strings.HasPrefix(trim, "|"):
			flush()
			var rows []string
			for ; i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "|"); i++ {
				rows = append(rows, strings.TrimSpace(lines[i]))
			}
			i--
			out.WriteString(table(rows))
		case reAdmon.MatchString(trim):
			flush()
			i = r.admonition(&out, lines, i)
		default:
			if k, _, _, _ := marker(line); k != "" {
				flush()
				i = r.list(&out, lines, i) - 1
				continue
			}
			para = append(para, trim)
		}
	}
	flush()
	return out.String()
}

// admonition renders a note box: !!! note "Title" and the lines indented under it.
// It gives the index of its last line.
func (r *renderer) admonition(out *strings.Builder, lines []string, i int) int {
	m := reAdmon.FindStringSubmatch(strings.TrimSpace(lines[i]))
	kind, title := strings.ToLower(m[1]), m[2]
	if !strings.Contains(lines[i], `"`) {
		title = strings.ToUpper(kind[:1]) + kind[1:]
	}
	body := indent(lines[i]) + 4
	var inner []string
	j := i + 1
	for ; j < len(lines); j++ {
		if strings.TrimSpace(lines[j]) != "" && indent(lines[j]) < body {
			break
		}
		inner = append(inner, dedent(lines[j], body))
	}
	fmt.Fprintf(out, "<div class=\"admonition %s\">\n", html.EscapeString(kind))
	if title != "" {
		fmt.Fprintf(out, "<p class=\"admonition-title\">%s</p>\n", Inline(title))
	}
	out.WriteString(r.blocks(inner))
	out.WriteString("</div>\n")
	for j > i+1 && strings.TrimSpace(lines[j-1]) == "" {
		j--
	}
	return j - 1
}

// list renders a list that starts at lines[i], with everything nested in its items,
// and gives the index of the first line after it.
func (r *renderer) list(out *strings.Builder, lines []string, i int) int {
	kind, base, _, _ := marker(lines[i])
	fmt.Fprintf(out, "<%s>\n", kind)
	for i < len(lines) {
		_, col, text, content := marker(lines[i])
		item := []string{text}
		blank := false
		j := i + 1
		for ; j < len(lines); j++ {
			l := lines[j]
			t := strings.TrimSpace(l)
			if t == "" {
				blank = true
				item = append(item, "")
				continue
			}
			li := indent(l)
			if li > col {
				d := content
				if li < d {
					d = li
				}
				item = append(item, dedent(l, d))
				blank = false
				continue
			}
			if !blank && !startsBlock(t) { // a lazy next line of the item
				item = append(item, t)
				continue
			}
			break
		}
		for len(item) > 1 && item[len(item)-1] == "" {
			item = item[:len(item)-1]
		}
		fmt.Fprintf(out, "<li>%s</li>\n", tight(r.blocks(item), item))
		i = j
		// blank lines between items of the same list
		for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
			i++
		}
		if i < len(lines) {
			if k2, c2, _, _ := marker(lines[i]); k2 == kind && c2 == base {
				continue
			}
		}
		break
	}
	fmt.Fprintf(out, "</%s>\n", kind)
	// give back the blank lines after the list
	for i > 0 && i <= len(lines) && strings.TrimSpace(lines[i-1]) == "" {
		i--
	}
	return i
}

// tight takes the <p> off the first paragraph of a list item without empty lines,
// as Markdown does for a simple list; an item with empty lines keeps its paragraphs.
func tight(body string, item []string) string {
	for _, l := range item {
		if l == "" {
			return strings.TrimSuffix(body, "\n")
		}
	}
	if strings.HasPrefix(body, "<p>") {
		end := strings.Index(body, "</p>\n")
		body = body[3:end] + "\n" + body[end+5:]
	}
	return strings.TrimSuffix(body, "\n")
}

func (r *renderer) heading(level int, text string) string {
	plain := Plain(text)
	id := Slug(plain)
	if n := r.ids[id]; n > 0 {
		r.ids[id] = n + 1
		id = fmt.Sprintf("%s_%d", id, n)
	} else {
		r.ids[id] = 1
	}
	r.heads = append(r.heads, Heading{Level: level, Text: plain, ID: id})
	return fmt.Sprintf("<h%d id=\"%s\">%s</h%d>\n", level, id, Inline(text), level)
}

func table(rows []string) string {
	var out strings.Builder
	out.WriteString("<table>\n")
	body := false
	for n, row := range rows {
		if n == 1 && reTableSp.MatchString(row) {
			continue // the line under the header
		}
		tag := "td"
		if n == 0 {
			tag = "th"
			out.WriteString("<thead>\n")
		} else if !body {
			body = true
			out.WriteString("<tbody>\n")
		}
		out.WriteString("<tr>")
		for _, cell := range cells(row) {
			fmt.Fprintf(&out, "<%s>%s</%s>", tag, Inline(cell), tag)
		}
		out.WriteString("</tr>\n")
		if n == 0 {
			out.WriteString("</thead>\n")
		}
	}
	if body {
		out.WriteString("</tbody>\n")
	}
	out.WriteString("</table>\n")
	return out.String()
}

// cells splits a table row on |, but not on a | inside `code`.
func cells(row string) []string {
	row = strings.TrimSpace(row)
	row = strings.TrimPrefix(row, "|")
	row = strings.TrimSuffix(row, "|")
	var out []string
	var cur strings.Builder
	code := false
	for _, c := range row {
		switch {
		case c == '`':
			code = !code
			cur.WriteRune(c)
		case c == '|' && !code:
			out = append(out, strings.TrimSpace(cur.String()))
			cur.Reset()
		default:
			cur.WriteRune(c)
		}
	}
	return append(out, strings.TrimSpace(cur.String()))
}

// Inline turns the Markdown inside a line into HTML: `code`, **bold**, *italic*,
// [links](url) and ![images](src). Everything else is escaped, so text can never
// become HTML.
func Inline(s string) string {
	// code spans first, kept aside, so **bold `code` text** still works
	parts := strings.Split(s, "`")
	var codes []string
	var b strings.Builder
	for n, p := range parts {
		switch {
		case n%2 == 1 && n < len(parts)-1:
			fmt.Fprintf(&b, "\x00%d\x00", len(codes))
			codes = append(codes, fmt.Sprintf("<code>%s</code>", html.EscapeString(p)))
		case n%2 == 1: // an odd ` without its partner: keep it as it is
			b.WriteString("`" + p)
		default:
			b.WriteString(p)
		}
	}
	out := format(b.String())
	for n, c := range codes {
		out = strings.Replace(out, fmt.Sprintf("\x00%d\x00", n), c, 1)
	}
	return out
}

// Href gives the address of a link in a page: a link to another page of the
// documentation (x.md, ../y/x.md#id) goes to its HTML page (x.html, ../y/x.html#id).
func Href(u string) string {
	if strings.Contains(u, "://") || strings.HasPrefix(u, "#") || strings.HasPrefix(u, "mailto:") {
		return u
	}
	p, frag, hasFrag := strings.Cut(u, "#")
	if strings.HasSuffix(strings.ToLower(p), ".md") {
		p = p[:len(p)-3] + ".html"
	}
	if hasFrag {
		return p + "#" + frag
	}
	return p
}

func format(s string) string {
	s = html.EscapeString(s)
	s = reImage.ReplaceAllStringFunc(s, func(m string) string {
		p := reImage.FindStringSubmatch(m)
		width := ""
		if w := reWidth.FindStringSubmatch(p[3]); w != nil {
			width = fmt.Sprintf(` width="%s"`, w[1])
		}
		class := ""
		if strings.Contains(p[3], "align=right") {
			class = ` class="right"`
		}
		return fmt.Sprintf(`<img src="%s" alt="%s"%s%s>`, p[2], p[1], width, class)
	})
	s = reLink.ReplaceAllStringFunc(s, func(m string) string {
		p := reLink.FindStringSubmatch(m)
		return fmt.Sprintf(`<a href="%s">%s</a>`, Href(p[2]), p[1])
	})
	s = reBold.ReplaceAllString(s, "<strong>$1</strong>")
	return reItalic.ReplaceAllString(s, "<em>$1</em>")
}

// Plain is the text of a line without its Markdown, e.g. for a title or an id.
func Plain(s string) string {
	s = reImage.ReplaceAllString(s, "")
	s = reLink.ReplaceAllString(s, "$1")
	return strings.TrimSpace(strings.NewReplacer("**", "", "*", "", "`", "").Replace(s))
}
