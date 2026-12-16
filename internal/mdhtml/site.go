package mdhtml

import (
	"bufio"
	"bytes"
	"fmt"
	"html"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// NavItem is an entry of the navigation of mkdocs.yml: a page (Path, relative to
// docs/) or a group of entries.
type NavItem struct {
	Title string
	Path  string
	Items []NavItem
}

// Site is what the pages need from mkdocs.yml: the name, the address of the site
// and the navigation.
type Site struct {
	Name string
	URL  string
	Logo string // theme logo, relative to docs/
	Nav  []NavItem
}

var reNavLine = regexp.MustCompile(`^(\s*)-\s+(?:(.+?):\s*(\S.*?)?|(\S+\.md))\s*$`)

// ParseMkDocs reads site_name, site_url, the theme logo and the nav of mkdocs.yml.
// It reads only the simple YAML these keys use, no more.
func ParseMkDocs(yml []byte) (Site, error) {
	var s Site
	type level struct {
		indent int
		items  *[]NavItem
	}
	var stack []level
	inNav := false
	sc := bufio.NewScanner(bytes.NewReader(yml))
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), " \t")
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		top := indent(line) == 0
		switch {
		case top && strings.HasPrefix(line, "site_name:"):
			s.Name = unquote(strings.TrimPrefix(line, "site_name:"))
		case top && strings.HasPrefix(line, "site_url:"):
			s.URL = strings.TrimRight(unquote(strings.TrimPrefix(line, "site_url:")), "/")
		case !top && !inNav && strings.HasPrefix(trim, "logo:") && s.Logo == "":
			s.Logo = unquote(strings.TrimPrefix(trim, "logo:"))
		case top && line == "nav:":
			inNav = true
			stack = []level{{-1, &s.Nav}}
		case top:
			inNav = false
		case inNav:
			m := reNavLine.FindStringSubmatch(line)
			if m == nil {
				return s, fmt.Errorf("mkdocs.yml: cannot read the nav line %q", trim)
			}
			ind := len(m[1])
			for len(stack) > 1 && ind <= stack[len(stack)-1].indent {
				stack = stack[:len(stack)-1]
			}
			parent := stack[len(stack)-1].items
			switch {
			case m[4] != "": // - path.md
				*parent = append(*parent, NavItem{Path: m[4]})
			case m[3] != "": // - Title: path.md
				*parent = append(*parent, NavItem{Title: unquote(m[2]), Path: unquote(m[3])})
			default: // - Title:   (a group)
				*parent = append(*parent, NavItem{Title: unquote(m[2])})
				g := &(*parent)[len(*parent)-1]
				stack = append(stack, level{ind, &g.Items})
			}
		}
	}
	if len(s.Nav) == 0 {
		return s, fmt.Errorf("mkdocs.yml has no nav")
	}
	return s, sc.Err()
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		s = s[1 : len(s)-1]
	}
	return s
}

// Pages lists the pages of the navigation in their order.
func (s Site) Pages() []NavItem {
	var out []NavItem
	var walk func([]NavItem)
	walk = func(items []NavItem) {
		for _, it := range items {
			if it.Path != "" {
				out = append(out, it)
			}
			walk(it.Items)
		}
	}
	walk(s.Nav)
	return out
}

// HTMLPath is the page made of a Markdown file: "usage/gui.md" → "usage/gui.html".
func HTMLPath(md string) string { return Href(md) }

// OnlineURL is the address of a page on the documentation site, latest version:
// "usage/gui.md" → "<site>/latest/usage/gui/".
func (s Site) OnlineURL(md string) string {
	if s.URL == "" {
		return ""
	}
	p := strings.TrimSuffix(md, ".md")
	switch {
	case p == "index":
		p = ""
	case strings.HasSuffix(p, "/index"):
		p = strings.TrimSuffix(p, "index")
	default:
		p += "/"
	}
	return s.URL + "/latest/" + p
}

// rel gives the address of target (relative to docs/) as seen from page.
func rel(page, target string) string {
	from := strings.Split(path.Dir(page), "/")
	to := strings.Split(target, "/")
	if from[0] == "." {
		from = nil
	}
	for len(from) > 0 && len(to) > 1 && from[0] == to[0] {
		from, to = from[1:], to[1:]
	}
	return strings.Repeat("../", len(from)) + strings.Join(to, "/")
}

// BuildSite writes the documentation from src (the docs folder) into dst: every
// .md file as an HTML page with the navigation of the site, every other file as it
// is. It gives the files it wrote, relative to dst.
func BuildSite(src fs.FS, site Site, dst string) ([]string, error) {
	var written []string
	err := fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() && p != "." && strings.HasPrefix(d.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		}
		data, err := fs.ReadFile(src, p)
		if err != nil {
			return err
		}
		out := p
		if strings.EqualFold(path.Ext(p), ".md") {
			out = HTMLPath(p)
			data = []byte(SitePage(site, p, string(data)))
		}
		full := filepath.Join(dst, filepath.FromSlash(out))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			return err
		}
		written = append(written, out)
		return nil
	})
	sort.Strings(written)
	return written, err
}

// SitePage is the HTML page of one Markdown file of the site (page is its path
// relative to docs/): the navigation on the left, the page with a list of its
// chapters, and a link to the same page on the documentation site.
func SitePage(site Site, page, md string) string {
	body, heads := Render(md)
	title := site.Name
	var chapters []Heading
	for _, h := range heads {
		if h.Level == 1 && title == site.Name {
			title = h.Text
		}
		if h.Level == 2 {
			chapters = append(chapters, h)
		}
	}
	if len(chapters) >= 3 {
		var toc strings.Builder
		toc.WriteString("<nav class=\"toc\"><div class=\"toc-title\">On this page</div>\n<ol>\n")
		for _, h := range chapters {
			fmt.Fprintf(&toc, "<li><a href=\"#%s\">%s</a></li>\n", h.ID, html.EscapeString(h.Text))
		}
		toc.WriteString("</ol></nav>\n")
		first := fmt.Sprintf("<h2 id=\"%s\">", chapters[0].ID)
		body = strings.Replace(body, first, toc.String()+first, 1)
	}

	var nav strings.Builder
	var walk func([]NavItem)
	walk = func(items []NavItem) {
		nav.WriteString("<ul>\n")
		for _, it := range items {
			name := it.Title
			if name == "" {
				name = strings.TrimSuffix(path.Base(it.Path), ".md")
			}
			switch {
			case it.Path == page:
				fmt.Fprintf(&nav, "<li class=\"current\">%s</li>\n", html.EscapeString(name))
			case it.Path != "":
				fmt.Fprintf(&nav, "<li><a href=\"%s\">%s</a></li>\n", html.EscapeString(rel(page, HTMLPath(it.Path))), html.EscapeString(name))
			default:
				fmt.Fprintf(&nav, "<li class=\"group\">%s\n", html.EscapeString(name))
				walk(it.Items)
				nav.WriteString("</li>\n")
			}
		}
		nav.WriteString("</ul>\n")
	}
	walk(site.Nav)

	var b strings.Builder
	b.WriteString("<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	pageTitle := title
	if title != site.Name {
		pageTitle = title + " – " + site.Name
	}
	fmt.Fprintf(&b, "<title>%s</title>\n<style>%s</style>\n</head>\n<body>\n", html.EscapeString(pageTitle), siteCSS)
	b.WriteString("<header class=\"top\">")
	home := html.EscapeString(rel(page, "index.html"))
	if site.Logo != "" {
		fmt.Fprintf(&b, "<a href=\"%s\"><img src=\"%s\" alt=\"\"></a>", home, html.EscapeString(rel(page, site.Logo)))
	}
	fmt.Fprintf(&b, "<a class=\"name\" href=\"%s\">%s</a>", home, html.EscapeString(site.Name))
	if u := site.OnlineURL(page); u != "" {
		fmt.Fprintf(&b, "<a class=\"online\" href=\"%s\">This page online (latest version)</a>", html.EscapeString(u))
	}
	b.WriteString("</header>\n<div class=\"layout\">\n<nav class=\"site\">\n")
	b.WriteString(nav.String())
	b.WriteString("</nav>\n<main>\n")
	b.WriteString(body)
	b.WriteString("</main>\n</div>\n</body>\n</html>\n")
	return b.String()
}

var reHref = regexp.MustCompile(`\]\(([^)\s]+)\)`)

// CheckSite finds what would break in the pages: a page of the nav that does not
// exist, a page that is not in the nav, a link to a page that does not exist, and a
// link to a heading (#id) that the page does not have.
func CheckSite(src fs.FS, site Site) []string {
	var problems []string
	ids := map[string]map[string]bool{}
	mds := map[string]string{}
	_ = fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.EqualFold(path.Ext(p), ".md") {
			data, _ := fs.ReadFile(src, p)
			mds[p] = string(data)
			_, heads := Render(string(data))
			ids[p] = map[string]bool{}
			for _, h := range heads {
				ids[p][h.ID] = true
			}
		}
		return nil
	})
	inNav := map[string]bool{}
	for _, it := range site.Pages() {
		inNav[it.Path] = true
		if _, ok := mds[it.Path]; !ok {
			problems = append(problems, "the nav names "+it.Path+", which does not exist")
		}
	}
	if site.Logo != "" {
		if _, err := fs.Stat(src, site.Logo); err != nil {
			problems = append(problems, "the logo "+site.Logo+" does not exist")
		}
	}
	var pages []string
	for p := range mds {
		pages = append(pages, p)
	}
	sort.Strings(pages)
	for _, p := range pages {
		if !inNav[p] {
			problems = append(problems, p+" is not in the nav")
		}
		md := mds[p]
		// links in code are not links
		var prose []string
		fence := false
		for _, l := range strings.Split(md, "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "```") {
				fence = !fence
				continue
			}
			if !fence {
				prose = append(prose, l)
			}
		}
		var text strings.Builder
		for n, part := range strings.Split(strings.Join(prose, "\n"), "`") {
			if n%2 == 0 {
				text.WriteString(part)
			}
		}
		for _, m := range reHref.FindAllStringSubmatch(text.String(), -1) {
			u := m[1]
			if strings.Contains(u, "://") || strings.HasPrefix(u, "mailto:") {
				continue
			}
			target, frag, _ := strings.Cut(u, "#")
			if target == "" {
				target = p
			} else {
				target = path.Clean(path.Join(path.Dir(p), target))
			}
			if !strings.EqualFold(path.Ext(target), ".md") {
				if _, err := fs.Stat(src, target); err != nil {
					problems = append(problems, fmt.Sprintf("%s: the link %s goes to a file that does not exist", p, u))
				}
				continue
			}
			if _, ok := mds[target]; !ok {
				problems = append(problems, fmt.Sprintf("%s: the link %s goes to a page that does not exist", p, u))
				continue
			}
			if frag != "" && !ids[target][frag] {
				problems = append(problems, fmt.Sprintf("%s: the link %s goes to a heading that %s does not have", p, u, target))
			}
		}
	}
	return problems
}

const siteCSS = `
  :root { --brand: #026E9F; --bg: #ffffff; --fg: #1d2733; --muted: #66717d; --line: #dde3e8;
          --zebra: #f4f7f9; --card: #f8fafb; --note: #e8f3f9; --warn: #fdf3e3; }
  @media (prefers-color-scheme: dark) {
    :root { --bg: #14191f; --fg: #e3e8ed; --muted: #9aa6b2; --line: #2c353f; --zebra: #1a2129;
            --card: #1a2027; --brand: #3d9fd0; --note: #16293a; --warn: #33291a; }
  }
  * { box-sizing: border-box; }
  body { margin: 0; background: var(--bg); color: var(--fg);
         font: 15px/1.6 -apple-system, "Segoe UI", Roboto, Helvetica, Arial, sans-serif; }
  header.top { display: flex; align-items: center; gap: 12px; padding: 10px 24px;
               background: var(--brand); color: #fff; position: sticky; top: 0; z-index: 2; }
  header.top img { height: 32px; display: block; }
  header.top a { color: #fff; }
  header.top .name { font-size: 18px; font-weight: 600; }
  header.top .online { margin-left: auto; font-size: 13px; opacity: .9; }
  .layout { display: flex; max-width: 1240px; margin: 0 auto; }
  nav.site { flex: 0 0 230px; padding: 20px 8px 40px 20px; font-size: 14px;
             position: sticky; top: 52px; align-self: flex-start; max-height: calc(100vh - 52px);
             overflow-y: auto; }
  nav.site ul { list-style: none; margin: 0; padding-left: 0; }
  nav.site ul ul { padding-left: 14px; }
  nav.site li { margin: 3px 0; }
  nav.site .group { font-weight: 600; color: var(--muted); margin-top: 10px; }
  nav.site .group li { font-weight: normal; }
  nav.site .current, nav.site .group li.current { font-weight: 700; color: var(--brand); }
  main { flex: 1; min-width: 0; padding: 8px 28px 64px; }
  a { color: var(--brand); text-decoration: none; }
  a:hover { text-decoration: underline; }
  h1 { color: var(--brand); font-size: 28px; margin: 18px 0 8px; }
  h2 { color: var(--brand); font-size: 21px; margin: 40px 0 10px; padding-bottom: 6px;
       border-bottom: 2px solid var(--brand); }
  h3 { font-size: 16.5px; margin: 26px 0 6px; }
  h1, h2, h3, h4 { scroll-margin-top: 64px; }
  p, li { max-width: 860px; }
  li { margin: 4px 0; }
  li > ul, li > ol { margin: 4px 0; }
  hr { border: 0; border-top: 1px solid var(--line); margin: 36px 0 12px; }
  img.right { float: right; margin: 0 0 12px 18px; }
  code { font-family: ui-monospace, "SF Mono", Menlo, Consolas, monospace; font-size: 13px;
         background: var(--card); border: 1px solid var(--line); border-radius: 4px; padding: 0 4px; }
  pre { background: var(--card); border: 1px solid var(--line); border-radius: 6px; padding: 10px 12px;
        overflow-x: auto; }
  pre code { border: 0; padding: 0; white-space: pre; }
  table { border-collapse: collapse; font-size: 14px; margin: 10px 0; display: block; overflow-x: auto; }
  th, td { border: 1px solid var(--line); padding: 6px 10px; text-align: left; vertical-align: top; }
  thead th { background: var(--brand); color: #fff; font-weight: 600; }
  tbody tr:nth-child(even) { background: var(--zebra); }
  .admonition { background: var(--note); border-left: 4px solid var(--brand); border-radius: 4px;
                padding: 4px 14px; margin: 14px 0; }
  .admonition.warning, .admonition.caution, .admonition.danger { background: var(--warn); border-color: #d08a1e; }
  .admonition-title { font-weight: 600; margin: 6px 0 2px; }
  .toc { background: var(--card); border: 1px solid var(--line); border-radius: 8px;
         padding: 12px 18px; margin: 20px 0; }
  .toc-title { font-weight: 600; color: var(--muted); }
  .toc ol { columns: 2; margin: 6px 0 0; padding-left: 22px; }
  .toc li { break-inside: avoid; margin: 0 0 6px; }
  @media (max-width: 800px) { .layout { display: block; } nav.site { position: static; max-height: none; }
                              .toc ol { columns: 1; } }
  @media print {
    header.top, nav.site { display: none; }
    body { font-size: 12px; }
    h2 { break-after: avoid; }
  }
`
