package mdhtml_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing/fstest"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"pgTestBuilder/internal/mdhtml"
)

var _ = Describe("Markdown to HTML", func() {
	render := func(md string) string {
		out, _ := mdhtml.Render(md)
		return out
	}

	Describe("headings", func() {
		It("gives every heading the id MkDocs gives it, so links written for the site work", func() {
			Expect(mdhtml.Slug("5. Locale in layers")).To(Equal("5-locale-in-layers"))
			Expect(mdhtml.Slug("3. Detection (the tool suggests, the DBA decides)")).To(Equal("3-detection-the-tool-suggests-the-dba-decides"))
			Expect(mdhtml.Slug("Packages (macOS, Windows, Linux)")).To(Equal("packages-macos-windows-linux"))
			Expect(mdhtml.Slug("Data folder (1.2.0)")).To(Equal("data-folder-120"))
			Expect(mdhtml.Slug("Masking – the design")).To(Equal("masking-the-design"))
			Expect(mdhtml.Slug("Créer un profil")).To(Equal("creer-un-profil"))
		})
		It("writes the heading with its id and lists it", func() {
			out, heads := mdhtml.Render("# Manual\n\n## Data folder\n\n### The `run` command")
			Expect(out).To(ContainSubstring(`<h1 id="manual">Manual</h1>`))
			Expect(out).To(ContainSubstring(`<h2 id="data-folder">Data folder</h2>`))
			Expect(out).To(ContainSubstring(`<h3 id="the-run-command">The <code>run</code> command</h3>`))
			Expect(heads).To(HaveLen(3))
			Expect(heads[1]).To(Equal(mdhtml.Heading{Level: 2, Text: "Data folder", ID: "data-folder"}))
		})
		It("numbers a second heading with the same text as MkDocs does", func() {
			out := render("## Tools\n\n## Tools")
			Expect(out).To(ContainSubstring(`id="tools"`))
			Expect(out).To(ContainSubstring(`id="tools_1"`))
		})
	})

	Describe("blocks", func() {
		It("joins the lines of a paragraph", func() {
			Expect(render("one\ntwo\n\nthree")).To(Equal("<p>one two</p>\n<p>three</p>\n"))
		})
		It("makes lists, with the next lines of an item", func() {
			Expect(render("- **Run**: runs\n  the query\n- Stop")).To(Equal(
				"<ul>\n<li><strong>Run</strong>: runs the query</li>\n<li>Stop</li>\n</ul>\n"))
			Expect(render("1. Connect.\n2. Pick a table.")).To(Equal(
				"<ol>\n<li>Connect.</li>\n<li>Pick a table.</li>\n</ol>\n"))
		})
		It("ends a paragraph where a list starts", func() {
			Expect(render("Select a table for:\n- Show")).To(Equal(
				"<p>Select a table for:</p>\n<ul>\n<li>Show</li>\n</ul>\n"))
		})
		It("nests lists by indenting", func() {
			out := render("- **Tables tab**: classes\n  - Full\n  - Driving\n    with a percentage\n- **Build**")
			Expect(out).To(Equal("<ul>\n<li><strong>Tables tab</strong>: classes\n<ul>\n<li>Full</li>\n" +
				"<li>Driving with a percentage</li>\n</ul></li>\n<li><strong>Build</strong></li>\n</ul>\n"))
		})
		It("keeps a code block inside a list item", func() {
			out := render("- Passwords from the file:\n\n  ```\n  host:5432:db:user:secret\n  ```\n\n- next")
			Expect(out).To(ContainSubstring("<pre><code>host:5432:db:user:secret</code></pre>"))
			Expect(strings.Count(out, "<ul>")).To(Equal(1))
			Expect(out).To(ContainSubstring("<li><p>Passwords from the file:</p>\n<pre>"))
			Expect(out).To(ContainSubstring("<li>next</li>"))
		})
		It("ends a list at a paragraph that is not indented", func() {
			Expect(render("- one\n\nAfter.")).To(Equal("<ul>\n<li>one</li>\n</ul>\n<p>After.</p>\n"))
		})
		It("makes a table with a header", func() {
			out := render("| System | Data folder |\n|---|---|\n| macOS | `/Users/Shared/pgTestBuilder` |\n| Linux | `a|b` |")
			Expect(out).To(ContainSubstring("<thead>\n<tr><th>System</th><th>Data folder</th></tr>\n</thead>"))
			Expect(out).To(ContainSubstring("<tbody>\n<tr><td>macOS</td><td><code>/Users/Shared/pgTestBuilder</code></td></tr>"))
			Expect(out).To(ContainSubstring("<td><code>a|b</code></td>"))
			Expect(out).NotTo(ContainSubstring("---"))
		})
		It("keeps code blocks as they are, escaped", func() {
			Expect(render("```bash\npgTestBuilder run --profile <x> & y\n```")).To(Equal(
				"<pre><code>pgTestBuilder run --profile &lt;x&gt; &amp; y</code></pre>\n"))
		})
		It("draws a line for ---", func() {
			Expect(render("text\n\n---\nNibble-IT")).To(Equal("<p>text</p>\n<hr>\n<p>Nibble-IT</p>\n"))
		})
		It("makes a note box of !!! with the lines under it", func() {
			out := render("!!! note \"The tool suggests, the DBA decides\"\n    Nothing is applied\n    without your choice.\n\nAfter.")
			Expect(out).To(Equal("<div class=\"admonition note\">\n<p class=\"admonition-title\">The tool suggests, the DBA decides</p>\n" +
				"<p>Nothing is applied without your choice.</p>\n</div>\n<p>After.</p>\n"))
			Expect(render("!!! warning\n    Careful.")).To(ContainSubstring(`<p class="admonition-title">Warning</p>`))
		})
	})

	Describe("text in a line", func() {
		It("knows bold, italic, code and links", func() {
			Expect(mdhtml.Inline("**Run** and *Help › About* or `F5`, see [the site](https://www.nibble-it.nl)")).To(Equal(
				`<strong>Run</strong> and <em>Help › About</em> or <code>F5</code>, see <a href="https://www.nibble-it.nl">the site</a>`))
		})
		It("sends a link to another page of the documentation to its HTML page", func() {
			Expect(mdhtml.Inline("[Masking](masking.md) and [§5](../design/masking-design.md#5-locale-in-layers) and [here](#top)")).To(Equal(
				`<a href="masking.html">Masking</a> and <a href="../design/masking-design.html#5-locale-in-layers">§5</a> and <a href="#top">here</a>`))
			Expect(mdhtml.Href("https://example.org/x.md")).To(Equal("https://example.org/x.md"))
		})
		It("shows an image, with its width", func() {
			Expect(mdhtml.Inline(`![pgTestBuilder](assets/logo.png){ width="96" align=right }`)).To(Equal(
				`<img src="assets/logo.png" alt="pgTestBuilder" width="96" class="right">`))
		})
		It("escapes everything else, also inside code", func() {
			Expect(mdhtml.Inline(`<script>alert("x")</script> and ` + "`<b>`")).To(Equal(
				`&lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt; and <code>&lt;b&gt;</code>`))
		})
		It("leaves a lone * or ` alone", func() {
			Expect(mdhtml.Inline("5 * 3 and a ` here")).To(Equal("5 * 3 and a ` here"))
		})
		It("gives the plain text of a line", func() {
			Expect(mdhtml.Plain("**Run** `F5` [site](x)")).To(Equal("Run F5 site"))
		})
	})

	Describe("the site", func() {
		yml := []byte(`site_name: pgTestBuilder
site_url: https://example.org/pgTestBuilder/
theme:
  name: material
  logo: assets/logo.png
plugins:
  - search
# Navigation
nav:
  - Getting started: index.md
  - Usage:
      - Using the window: usage/gui.md
      - usage/cli.md
  - Releases: releases.md
`)
		docs := fstest.MapFS{
			"index.md":        {Data: []byte("# pgTestBuilder\n\nSee [the window](usage/gui.md#tabs) and [cli](usage/cli.md).\n")},
			"usage/gui.md":    {Data: []byte("# Using the window\n\n## Tabs\n\n## Log\n\n## Build\n\nBack to [start](../index.md), `[not a link](x.md)`.\n")},
			"usage/cli.md":    {Data: []byte("# Command line\n\n```\n[not](checked.md)\n```\n")},
			"releases.md":     {Data: []byte("# Releases\n")},
			"assets/logo.png": {Data: []byte("png")},
		}

		It("reads the name, the address, the logo and the navigation of mkdocs.yml", func() {
			site, err := mdhtml.ParseMkDocs(yml)
			Expect(err).NotTo(HaveOccurred())
			Expect(site.Name).To(Equal("pgTestBuilder"))
			Expect(site.URL).To(Equal("https://example.org/pgTestBuilder"))
			Expect(site.Logo).To(Equal("assets/logo.png"))
			Expect(site.Nav).To(HaveLen(3))
			Expect(site.Nav[1].Title).To(Equal("Usage"))
			Expect(site.Nav[1].Items).To(Equal([]mdhtml.NavItem{{Title: "Using the window", Path: "usage/gui.md"}, {Path: "usage/cli.md"}}))
			var paths []string
			for _, p := range site.Pages() {
				paths = append(paths, p.Path)
			}
			Expect(paths).To(Equal([]string{"index.md", "usage/gui.md", "usage/cli.md", "releases.md"}))
			Expect(site.OnlineURL("usage/gui.md")).To(Equal("https://example.org/pgTestBuilder/latest/usage/gui/"))
			Expect(site.OnlineURL("index.md")).To(Equal("https://example.org/pgTestBuilder/latest/"))
		})
		It("refuses a mkdocs.yml without a nav", func() {
			_, err := mdhtml.ParseMkDocs([]byte("site_name: x\n"))
			Expect(err).To(HaveOccurred())
		})
		It("writes every page as HTML with the navigation, and the other files as they are", func() {
			site, _ := mdhtml.ParseMkDocs(yml)
			dst := GinkgoT().TempDir()
			files, err := mdhtml.BuildSite(docs, site, dst)
			Expect(err).NotTo(HaveOccurred())
			Expect(files).To(Equal([]string{"assets/logo.png", "index.html", "releases.html", "usage/cli.html", "usage/gui.html"}))
			page, err := os.ReadFile(filepath.Join(dst, "usage", "gui.html"))
			Expect(err).NotTo(HaveOccurred())
			p := string(page)
			Expect(p).To(HavePrefix("<!DOCTYPE html>"))
			Expect(p).To(ContainSubstring("<title>Using the window – pgTestBuilder</title>"))
			Expect(p).To(ContainSubstring(`<li class="current">Using the window</li>`))
			Expect(p).To(ContainSubstring(`<li><a href="../releases.html">Releases</a></li>`))
			Expect(p).To(ContainSubstring(`<li><a href="cli.html">cli</a></li>`))
			Expect(p).To(ContainSubstring(`<img src="../assets/logo.png"`))
			Expect(p).To(ContainSubstring(`<a href="../index.html">start</a>`))
			Expect(p).To(ContainSubstring(`href="https://example.org/pgTestBuilder/latest/usage/gui/"`))
			Expect(p).To(ContainSubstring(`<div class="toc-title">On this page</div>`))
			Expect(p).NotTo(ContainSubstring(`src="http`))
			Expect(p).NotTo(ContainSubstring("@import"))
		})
		It("finds nothing wrong in a correct site", func() {
			site, _ := mdhtml.ParseMkDocs(yml)
			Expect(mdhtml.CheckSite(docs, site)).To(BeEmpty())
		})
		It("finds missing pages, pages outside the nav and broken links", func() {
			site, _ := mdhtml.ParseMkDocs(yml)
			bad := fstest.MapFS{
				"index.md":     {Data: []byte("# x\n[a](usage/gui.md#nope) [b](gone.md) [c](img.png)\n")},
				"usage/gui.md": {Data: []byte("# y\n")},
				"extra.md":     {Data: []byte("# z\n")},
			}
			Expect(mdhtml.CheckSite(bad, site)).To(ConsistOf(
				"the nav names usage/cli.md, which does not exist",
				"the nav names releases.md, which does not exist",
				"the logo assets/logo.png does not exist",
				"extra.md is not in the nav",
				"index.md: the link usage/gui.md#nope goes to a heading that usage/gui.md does not have",
				"index.md: the link gone.md goes to a page that does not exist",
				"index.md: the link img.png goes to a file that does not exist",
			))
		})
	})
})
