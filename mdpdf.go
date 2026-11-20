package main

// Markdown report → PDF, written with the Go standard library only.
//
// It understands the Markdown the audit report (and a template.md) uses:
// headings, paragraphs, **bold**, *italic*, `code`, tables, lists, block
// quotes, fenced code blocks, horizontal rules, <details>/<summary>, HTML
// comments (left out) and images (![alt](logo.png) or <img src=".." width="..">,
// PNG, JPEG or GIF, relative to the audit folder). Text uses the standard PDF
// fonts (Helvetica, Courier) in Windows-1252: characters outside it are
// replaced (→ becomes ->, others ?).

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type pdfFont int

const (
	fReg pdfFont = iota
	fBold
	fItal
	fMono
	fMonoB
)

var pdfFontNames = [...]string{"Helvetica", "Helvetica-Bold", "Helvetica-Oblique", "Courier", "Courier-Bold"}

const (
	pgW, pgH         = 595.28, 841.89 // A4
	mLeft, mRight    = 50.0, 50.0
	mTop, mBottom    = 50.0, 60.0
	bodySize         = 9.5
	tableSize        = 8.0
	codeSize         = 7.0
	pdfContentWidth  = pgW - mLeft - mRight
	pdfTablePad      = 3.0
	pdfListIndent    = 14.0
	pdfQuoteIndent   = 12.0
	pdfMaxImageWidth = pdfContentWidth
)

// ---------- text ----------

var winAnsiExtra = map[rune]byte{
	'€': 0x80, '‚': 0x82, 'ƒ': 0x83, '„': 0x84, '…': 0x85, '†': 0x86, '‡': 0x87, 'ˆ': 0x88, '‰': 0x89,
	'Š': 0x8A, '‹': 0x8B, 'Œ': 0x8C, 'Ž': 0x8E, '‘': 0x91, '’': 0x92, '“': 0x93, '”': 0x94, '•': 0x95,
	'–': 0x96, '—': 0x97, '˜': 0x98, '™': 0x99, 'š': 0x9A, '›': 0x9B, 'œ': 0x9C, 'ž': 0x9E, 'Ÿ': 0x9F,
}

var winAnsiSubst = map[rune]string{
	'→': "->", '←': "<-", '↔': "<->", '⇒': "=>", '≥': ">=", '≤': "<=", '≠': "!=", '✓': "v", '✔': "v",
	'✗': "x", '⚠': "!", '\t': "    ", ' ': " ", ' ': " ", ' ': " ", '−': "-",
}

// toWin converts UTF-8 to Windows-1252.
func toWin(s string) []byte {
	b := make([]byte, 0, len(s))
	for _, r := range s {
		switch {
		case r >= 32 && r < 127:
			b = append(b, byte(r))
		case r >= 0xA0 && r <= 0xFF:
			b = append(b, byte(r))
		default:
			if c, ok := winAnsiExtra[r]; ok {
				b = append(b, c)
			} else if t, ok := winAnsiSubst[r]; ok {
				b = append(b, t...)
			} else if r >= 32 {
				b = append(b, '?')
			}
		}
	}
	return b
}

func charWidth(f pdfFont, c byte) float64 {
	var w uint16
	switch f {
	case fMono, fMonoB:
		return 600
	case fBold:
		w = wHelvB[c]
	case fItal:
		w = wHelvI[c]
	default:
		w = wHelv[c]
	}
	if w == 0 {
		return 556
	}
	return float64(w)
}

func textWidth(f pdfFont, size float64, s []byte) float64 {
	var w float64
	for _, c := range s {
		w += charWidth(f, c)
	}
	return w * size / 1000
}

// run is a piece of text in one font.
type run struct {
	text []byte
	font pdfFont
}

var (
	mdLinkRe    = regexp.MustCompile(`\[([^\]]*)\]\(([^)\s]*)\)`)
	mdInlineTag = regexp.MustCompile(`</?[a-zA-Z][^<>]*>`)
)

// parseInline splits Markdown inline text into runs: **bold**, *italic*, `code`.
func parseInline(s string, bold bool) []run {
	var runs []run
	var cur strings.Builder
	italic := false
	font := func(code bool) pdfFont {
		switch {
		case code && bold:
			return fMonoB
		case code:
			return fMono
		case bold:
			return fBold
		case italic:
			return fItal
		}
		return fReg
	}
	flush := func() {
		if cur.Len() > 0 {
			runs = append(runs, run{toWin(cur.String()), font(false)})
			cur.Reset()
		}
	}
	// closes reports whether a delimiter d opened at i has a matching close.
	closes := func(i int, d string) bool {
		if i+len(d) >= len(s) || s[i+len(d)] == ' ' {
			return false
		}
		j := strings.Index(s[i+len(d):], d)
		return j > 0 && s[i+len(d)+j-1] != ' '
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && strings.IndexByte("\\`*_|[]()#<>!-", s[i+1]) >= 0:
			cur.WriteByte(s[i+1])
			i += 2
		case c == '`':
			j := strings.IndexByte(s[i+1:], '`')
			if j < 0 {
				cur.WriteByte(c)
				i++
				continue
			}
			flush()
			runs = append(runs, run{toWin(s[i+1 : i+1+j]), font(true)})
			i += j + 2
		case strings.HasPrefix(s[i:], "**"):
			if bold || closes(i, "**") {
				flush()
				bold = !bold
			} else {
				cur.WriteString("**")
			}
			i += 2
		case c == '*':
			if italic || closes(i, "*") {
				flush()
				italic = !italic
			} else {
				cur.WriteByte(c)
			}
			i++
		case c == '[':
			if m := mdLinkRe.FindStringSubmatchIndex(s[i:]); m != nil && m[0] == 0 {
				cur.WriteString(s[i+m[2] : i+m[3]])
				i += m[1]
				continue
			}
			cur.WriteByte(c)
			i++
		case c == '<':
			if m := mdInlineTag.FindStringIndex(s[i:]); m != nil && m[0] == 0 {
				i += m[1]
				continue
			}
			cur.WriteByte(c)
			i++
		default:
			cur.WriteByte(c)
			i++
		}
	}
	flush()
	return runs
}

// word is a piece of a line: text in one font, with or without a space before it.
type word struct {
	text  []byte
	font  pdfFont
	space bool
}

func runsToWords(runs []run) []word {
	var ws []word
	space := false
	for _, r := range runs {
		parts := bytes.Split(r.text, []byte(" "))
		for k, p := range parts {
			if k > 0 {
				space = true
			}
			if len(p) == 0 {
				continue
			}
			ws = append(ws, word{p, r.font, space && len(ws) > 0})
			space = false
		}
	}
	return ws
}

// wrap breaks words into lines of at most width points.
func wrap(ws []word, size, width float64) [][]word {
	var lines [][]word
	var line []word
	x := 0.0
	for _, w := range ws {
		sp := 0.0
		if w.space && len(line) > 0 {
			sp = charWidth(w.font, ' ') * size / 1000
		}
		ww := textWidth(w.font, size, w.text)
		if len(line) > 0 && x+sp+ww > width {
			lines = append(lines, line)
			line, x, sp = nil, 0, 0
		}
		// a word longer than the line is cut
		for ww > width && len(w.text) > 1 {
			n, cw := 0, 0.0
			for n < len(w.text) && cw+charWidth(w.font, w.text[n])*size/1000 <= width-x {
				cw += charWidth(w.font, w.text[n]) * size / 1000
				n++
			}
			if n == 0 {
				if len(line) > 0 {
					lines = append(lines, line)
					line, x = nil, 0
					continue
				}
				n = 1
			}
			line = append(line, word{w.text[:n], w.font, false})
			lines = append(lines, line)
			line, x = nil, 0
			w = word{w.text[n:], w.font, false}
			ww = textWidth(w.font, size, w.text)
		}
		if len(line) == 0 {
			w.space = false
			sp = 0
		}
		line = append(line, w)
		x += sp + ww
	}
	if len(line) > 0 {
		lines = append(lines, line)
	}
	return lines
}

func lineWidth(line []word, size float64) float64 {
	x := 0.0
	for i, w := range line {
		if i > 0 && w.space {
			x += charWidth(w.font, ' ') * size / 1000
		}
		x += textWidth(w.font, size, w.text)
	}
	return x
}

// ---------- colours ----------

// pdfColor is a fill / stroke colour; a grey is written as a grey (g / G).
type pdfColor struct {
	r, g, b float64
	set     bool
}

func gray(v float64) pdfColor { return pdfColor{v, v, v, true} }

func (c pdfColor) fill() string {
	if c.r == c.g && c.g == c.b {
		return fmt.Sprintf("%.3g g", c.r)
	}
	return fmt.Sprintf("%.3g %.3g %.3g rg", c.r, c.g, c.b)
}

func (c pdfColor) stroke() string {
	if c.r == c.g && c.g == c.b {
		return fmt.Sprintf("%.3g G", c.r)
	}
	return fmt.Sprintf("%.3g %.3g %.3g RG", c.r, c.g, c.b)
}

// pdfTheme: the colours of the PDF. The default is black, white and grey; a
// report template can set colours with a comment line (see parsePDFStyle):
//
//	<!-- pdf-style: text=1E2A3A heading=1E2A3A accent=E8A020 section=1E2A3A ... -->
type pdfTheme struct {
	text          pdfColor // body text
	heading       pdfColor // # and ### headings
	accent        pdfColor // line under the # heading, quote bar, ### headings when set
	rule          pdfColor // line under # and ## headings (when no accent / section)
	section       pdfColor // ## headings as a filled band (unset: text with a line)
	sectionText   pdfColor // text on the band
	tableHead     pdfColor // table header fill
	tableHeadText pdfColor // table header text
	stripe        pdfColor // every other table row (unset: none)
	lines         pdfColor // table lines
	quoteFill     pdfColor // background of a > quote (unset: none)
	muted         pdfColor // footer
}

var defaultPDFTheme = pdfTheme{
	text: gray(0), heading: gray(0), accent: gray(0.6), rule: gray(0.75),
	tableHead: gray(0.91), tableHeadText: gray(0), lines: gray(0.8), muted: gray(0.4),
}

var pdfStyleRe = regexp.MustCompile(`(?i)<!--\s*pdf-style:([^>]*?)-->`)

// parsePDFStyle reads the pdf-style comment of a template (key=RRGGBB pairs).
func parsePDFStyle(md string) (pdfTheme, []string) {
	t := defaultPDFTheme
	m := pdfStyleRe.FindStringSubmatch(md)
	if m == nil {
		return t, nil
	}
	fields := map[string]*pdfColor{
		"text": &t.text, "heading": &t.heading, "accent": &t.accent, "rule": &t.rule,
		"section": &t.section, "section-text": &t.sectionText, "table-head": &t.tableHead,
		"table-head-text": &t.tableHeadText, "stripe": &t.stripe, "lines": &t.lines,
		"quote-fill": &t.quoteFill, "muted": &t.muted,
	}
	var notes []string
	for _, kv := range strings.Fields(m[1]) {
		k, v, ok := strings.Cut(kv, "=")
		f := fields[strings.ToLower(k)]
		v = strings.TrimPrefix(v, "#")
		n, err := strconv.ParseUint(v, 16, 32)
		if !ok || f == nil || err != nil || len(v) != 6 {
			notes = append(notes, "pdf-style: "+kv+" not understood (use name=RRGGBB)")
			continue
		}
		*f = pdfColor{float64(n>>16&255) / 255, float64(n>>8&255) / 255, float64(n&255) / 255, true}
	}
	if t.section.set && !t.sectionText.set {
		t.sectionText = gray(1)
	}
	return t, notes
}

// ---------- document ----------

type pdfImage struct {
	w, h int
	data []byte // zlib-compressed RGB
}

type pdfDoc struct {
	pages  []*bytes.Buffer
	cur    *bytes.Buffer
	y      float64
	dir    string
	title  string
	images []pdfImage
	imgIDs map[string]int
	notes  []string // problems that did not stop the PDF (e.g. an image that is missing)
	theme  pdfTheme
	ink    pdfColor // colour of the text drawn now
}

func (d *pdfDoc) newPage() {
	d.cur = &bytes.Buffer{}
	d.pages = append(d.pages, d.cur)
	d.y = pgH - mTop
}

// need starts a new page when less than h points are left.
func (d *pdfDoc) need(h float64) {
	if d.cur == nil || d.y-h < mBottom {
		d.newPage()
	}
}

func (d *pdfDoc) space(h float64) {
	if d.cur != nil && d.y < pgH-mTop {
		d.y -= h
	}
}

func pdfEscape(b []byte) []byte {
	var o bytes.Buffer
	for _, c := range b {
		if c == '(' || c == ')' || c == '\\' {
			o.WriteByte('\\')
		}
		o.WriteByte(c)
	}
	return o.Bytes()
}

func (d *pdfDoc) drawText(x, y float64, f pdfFont, size float64, s []byte, c pdfColor) {
	fmt.Fprintf(d.cur, "BT %s /F%d %.2f Tf %.2f %.2f Td (%s) Tj ET\n", c.fill(), int(f)+1, size, x, y, pdfEscape(s))
}

func (d *pdfDoc) drawLine(line []word, x, baseline, size float64) {
	for i, w := range line {
		if i > 0 && w.space {
			x += charWidth(w.font, ' ') * size / 1000
		}
		d.drawText(x, baseline, w.font, size, w.text, d.ink)
		x += textWidth(w.font, size, w.text)
	}
}

func (d *pdfDoc) fillRect(x, y, w, h float64, c pdfColor) {
	fmt.Fprintf(d.cur, "%s %.2f %.2f %.2f %.2f re f 0 g\n", c.fill(), x, y, w, h)
}

func (d *pdfDoc) hline(x1, x2, y float64, c pdfColor, width float64) {
	fmt.Fprintf(d.cur, "%s %.2f w %.2f %.2f m %.2f %.2f l S 0 G\n", c.stroke(), width, x1, y, x2, y)
}

func (d *pdfDoc) vline(x, y1, y2 float64, c pdfColor, width float64) {
	fmt.Fprintf(d.cur, "%s %.2f w %.2f %.2f m %.2f %.2f l S 0 G\n", c.stroke(), width, x, y1, x, y2)
}

// paragraph writes wrapped text; first is drawn before the first line (a bullet).
func (d *pdfDoc) paragraph(runs []run, size, x, width float64, first []byte) {
	lh := size * 1.38
	lines := wrap(runsToWords(runs), size, width)
	if len(lines) == 0 && first == nil {
		return
	}
	if len(lines) == 0 {
		lines = [][]word{nil}
	}
	for i, l := range lines {
		d.need(lh)
		base := d.y - size
		if i == 0 && first != nil {
			d.drawText(x-pdfListIndent+3, base, fReg, size, first, d.ink)
		}
		d.drawLine(l, x, base, size)
		d.y -= lh
	}
}

func (d *pdfDoc) heading(level int, text string) {
	sizes := map[int]float64{1: 18, 2: 13.5, 3: 11, 4: 10, 5: 9.5, 6: 9.5}
	size := sizes[level]
	before := map[int]float64{1: 4, 2: 16, 3: 11, 4: 9, 5: 8, 6: 8}[level]
	if d.cur != nil && d.y < pgH-mTop {
		d.y -= before
	}
	d.need(size*1.4 + 40) // keep with what follows
	if d.title == "" && level == 1 {
		d.title = strings.TrimSpace(mdInlineTag.ReplaceAllString(strings.NewReplacer("`", "", "**", "").Replace(text), ""))
	}
	th := d.theme
	if level == 2 && th.section.set {
		// a filled band with the heading in it, like a slide title bar
		lines := wrap(runsToWords(parseInline(text, true)), size, pdfContentWidth-16)
		h := float64(len(lines))*size*1.38 + 10
		d.fillRect(mLeft, d.y-h, pdfContentWidth, h, th.section)
		d.ink = th.sectionText
		y := d.y - 5
		for _, l := range lines {
			d.drawLine(l, mLeft+8, y-size, size)
			y -= size * 1.38
		}
		d.ink = th.text
		d.y -= h + 6
		return
	}
	d.ink = th.heading
	if level == 3 && th.accent != defaultPDFTheme.accent {
		d.ink = th.accent
	}
	d.paragraph(parseInline(text, true), size, mLeft, pdfContentWidth, nil)
	d.ink = th.text
	switch {
	case level == 1 && th.accent != defaultPDFTheme.accent:
		d.fillRect(mLeft, d.y-1.5, 120, 2.5, th.accent) // short accent bar, as on the title slide
		d.y -= 10
	case level <= 2:
		d.hline(mLeft, pgW-mRight, d.y+size*0.15, th.rule, 0.6)
		d.y -= 5
	default:
		d.y -= 2
	}
}

func (d *pdfDoc) codeBlock(lines []string) {
	lh := codeSize * 1.3
	cw := (pdfContentWidth - 8) / (codeSize * 0.6)
	maxChars := int(cw)
	var out [][]byte
	for _, l := range lines {
		b := toWin(l)
		for len(b) > maxChars {
			out = append(out, b[:maxChars])
			b = append([]byte("  "), b[maxChars:]...)
		}
		out = append(out, b)
	}
	d.need(lh*2 + 4)
	d.y -= 2
	for _, b := range out {
		d.need(lh)
		d.fillRect(mLeft, d.y-lh, pdfContentWidth, lh, gray(0.95))
		d.drawText(mLeft+4, d.y-codeSize-0.5, fMono, codeSize, b, d.theme.text)
		d.y -= lh
	}
	d.y -= 6
}

func splitTableRow(l string) []string {
	l = strings.TrimSpace(l)
	l = strings.TrimPrefix(l, "|")
	if strings.HasSuffix(l, "|") && !strings.HasSuffix(l, "\\|") {
		l = l[:len(l)-1]
	}
	var cells []string
	var cur strings.Builder
	inCode := false
	for i := 0; i < len(l); i++ {
		c := l[i]
		switch {
		case c == '\\' && i+1 < len(l) && l[i+1] == '|':
			cur.WriteString("\\|")
			i++
		case c == '`':
			inCode = !inCode
			cur.WriteByte(c)
		case c == '|' && !inCode:
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	return append(cells, strings.TrimSpace(cur.String()))
}

var tableSepRe = regexp.MustCompile(`^\s*\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)*\|?\s*$`)

func (d *pdfDoc) table(lines []string) {
	var header []string
	var rows [][]string
	for i, l := range lines {
		if i == 1 && tableSepRe.MatchString(l) {
			continue
		}
		cells := splitTableRow(l)
		if i == 0 {
			header = cells
		} else {
			rows = append(rows, cells)
		}
	}
	n := len(header)
	for _, r := range rows {
		if len(r) > n {
			n = len(r)
		}
	}
	if n == 0 {
		return
	}
	hasHeader := false
	for _, h := range header {
		if h != "" {
			hasHeader = true
		}
	}
	size := tableSize
	lh := size * 1.3
	cellWords := func(s string, bold bool) []word { return runsToWords(parseInline(s, bold)) }
	type cell struct{ words []word }
	build := func(r []string, bold bool) []cell {
		cs := make([]cell, n)
		for i := 0; i < n && i < len(r); i++ {
			cs[i] = cell{cellWords(r[i], bold)}
		}
		return cs
	}
	var hdr []cell
	if hasHeader {
		hdr = build(header, true)
	}
	body := make([][]cell, len(rows))
	for i, r := range rows {
		body[i] = build(r, false)
	}
	// natural widths
	nat := make([]float64, n)
	all := append([][]cell{}, body...)
	if hasHeader {
		all = append(all, hdr)
	}
	for _, r := range all {
		for i, c := range r {
			w := lineWidth(c.words, size) + 2*pdfTablePad
			if w > nat[i] {
				nat[i] = w
			}
		}
	}
	// share the width: narrow columns keep their width, the rest share what is left
	widths := make([]float64, n)
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	sort.Slice(idx, func(a, b int) bool { return nat[idx[a]] < nat[idx[b]] })
	left := pdfContentWidth
	for k, i := range idx {
		share := left / float64(n-k)
		widths[i] = nat[i]
		if widths[i] > share {
			widths[i] = share
		}
		if widths[i] < 20 {
			widths[i] = 20
		}
		left -= widths[i]
	}
	total := 0.0
	for _, w := range widths {
		total += w
	}
	rowLines := func(r []cell) ([][][]word, float64) {
		ls := make([][][]word, n)
		max := 1
		for i, c := range r {
			ls[i] = wrap(c.words, size, widths[i]-2*pdfTablePad)
			if len(ls[i]) > max {
				max = len(ls[i])
			}
		}
		return ls, float64(max)*lh + 2*pdfTablePad - 1
	}
	drawRow := func(r []cell, head bool, stripe bool) {
		ls, h := rowLines(r)
		if head {
			d.fillRect(mLeft, d.y-h, total, h, d.theme.tableHead)
			d.ink = d.theme.tableHeadText
		} else if stripe && d.theme.stripe.set {
			d.fillRect(mLeft, d.y-h, total, h, d.theme.stripe)
		}
		x := mLeft
		for i := range r {
			y := d.y - pdfTablePad
			for _, l := range ls[i] {
				d.drawLine(l, x+pdfTablePad, y-size+0.5, size)
				y -= lh
			}
			x += widths[i]
		}
		d.ink = d.theme.text
		d.y -= h
		d.hline(mLeft, mLeft+total, d.y, d.theme.lines, 0.4)
	}
	d.space(3)
	hh := 0.0
	if hasHeader {
		_, hh = rowLines(hdr)
	}
	for i, r := range body {
		_, h := rowLines(r)
		if d.cur == nil || d.y-h-hh*boolF(i == 0) < mBottom {
			d.newPage()
			if hasHeader {
				drawRow(hdr, true, false)
			}
		} else if i == 0 && hasHeader {
			drawRow(hdr, true, false)
		}
		drawRow(r, false, i%2 == 1)
	}
	if len(body) == 0 && hasHeader {
		d.need(hh)
		drawRow(hdr, true, false)
	}
	d.y -= 6
}

func boolF(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// ---------- images ----------

var (
	mdImageRe  = regexp.MustCompile(`^\s*!\[([^\]]*)\]\(\s*<?([^)\s>]+)>?(?:\s+"[^"]*")?\s*\)\s*$`)
	htmlImgRe  = regexp.MustCompile(`(?i)^\s*<img\s[^>]*>\s*$`)
	htmlAttrRe = regexp.MustCompile(`(?i)(src|width|height|alt)\s*=\s*"([^"]*)"`)
)

func (d *pdfDoc) loadImage(path string) (int, error) {
	if id, ok := d.imgIDs[path]; ok {
		return id, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return 0, err
	}
	bnd := img.Bounds()
	raw := make([]byte, 0, bnd.Dx()*bnd.Dy()*3)
	for y := bnd.Min.Y; y < bnd.Max.Y; y++ {
		for x := bnd.Min.X; x < bnd.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			a := uint32(c.A)
			blend := func(v uint8) byte { return byte((uint32(v)*a + 255*(255-a)) / 255) } // on white
			raw = append(raw, blend(c.R), blend(c.G), blend(c.B))
		}
	}
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write(raw)
	zw.Close()
	d.images = append(d.images, pdfImage{bnd.Dx(), bnd.Dy(), z.Bytes()})
	id := len(d.images)
	if d.imgIDs == nil {
		d.imgIDs = map[string]int{}
	}
	d.imgIDs[path] = id
	return id, nil
}

// image draws an image; width and height are in CSS pixels (0 = natural size).
func (d *pdfDoc) image(src, alt string, wPx, hPx float64) {
	path := src
	if !filepath.IsAbs(path) {
		path = filepath.Join(d.dir, filepath.FromSlash(src))
	}
	id, err := d.loadImage(path)
	if err != nil {
		// left out of the report; the app logs it (a missing logo is not worth a line in the PDF)
		d.notes = append(d.notes, "image "+src+" left out: "+err.Error())
		return
	}
	im := d.images[id-1]
	const px = 0.75 // points per CSS pixel
	w, h := float64(im.w)*px, float64(im.h)*px
	switch {
	case wPx > 0 && hPx > 0:
		w, h = wPx*px, hPx*px
	case wPx > 0:
		w, h = wPx*px, wPx*px*float64(im.h)/float64(im.w)
	case hPx > 0:
		w, h = hPx*px*float64(im.w)/float64(im.h), hPx*px
	}
	if w > pdfMaxImageWidth {
		h, w = h*pdfMaxImageWidth/w, pdfMaxImageWidth
	}
	if max := pgH - mTop - mBottom; h > max {
		w, h = w*max/h, max
	}
	d.need(h + 4)
	d.y -= 2
	fmt.Fprintf(d.cur, "q %.2f 0 0 %.2f %.2f %.2f cm /Im%d Do Q\n", w, h, mLeft, d.y-h, id)
	d.y -= h + 6
	_ = alt
}

// ---------- Markdown blocks ----------

var (
	mdHeadingRe = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)
	mdListRe    = regexp.MustCompile(`^(\s*)([-*+]|\d+[.)])\s+(.*)$`)
	mdHRRe      = regexp.MustCompile(`^\s*(-\s*-\s*-[-\s]*|\*\s*\*\s*\*[*\s]*|_\s*_\s*_[_\s]*)$`)
	mdSummaryRe = regexp.MustCompile(`(?i)<summary>(.*?)</summary>`)
)

// MarkdownPDF renders Markdown as an A4 PDF; images are looked up in dir.
func MarkdownPDF(md, dir string, created time.Time) []byte {
	b, _ := markdownPDF(md, dir, created)
	return b
}

// markdownPDF also returns notes about what was left out (missing images).
func markdownPDF(md, dir string, created time.Time) ([]byte, []string) {
	theme, styleNotes := parsePDFStyle(md)
	md = mdComment.ReplaceAllString(strings.ReplaceAll(md, "\r\n", "\n"), "")
	lines := strings.Split(md, "\n")
	d := &pdfDoc{dir: dir, theme: theme, ink: theme.text, notes: styleNotes}
	d.newPage()
	var para []string
	flush := func() {
		if len(para) > 0 {
			d.paragraph(parseInline(strings.Join(para, " "), false), bodySize, mLeft, pdfContentWidth, nil)
			d.y -= bodySize * 0.6
			para = nil
		}
	}
	isBlockStart := func(l string) bool {
		t := strings.TrimSpace(l)
		return t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "|") || strings.HasPrefix(t, "```") ||
			strings.HasPrefix(t, ">") || strings.HasPrefix(t, "<") || mdListRe.MatchString(l) || mdHRRe.MatchString(l) || mdImageRe.MatchString(l)
	}
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		t := strings.TrimSpace(l)
		switch {
		case t == "":
			flush()
		case strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~"):
			flush()
			fence := t[:3]
			var code []string
			for i++; i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), fence); i++ {
				code = append(code, lines[i])
			}
			d.codeBlock(code)
		case mdHeadingRe.MatchString(t):
			flush()
			m := mdHeadingRe.FindStringSubmatch(t)
			d.heading(len(m[1]), m[2])
		case strings.HasPrefix(t, "|"):
			flush()
			var tl []string
			for ; i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "|"); i++ {
				tl = append(tl, lines[i])
			}
			i--
			d.table(tl)
		case mdHRRe.MatchString(t) && len(para) == 0:
			flush()
			d.need(10)
			d.y -= 4
			d.hline(mLeft, pgW-mRight, d.y, d.theme.accent, 0.6)
			d.y -= 6
		case strings.HasPrefix(t, ">"):
			flush()
			var q []string
			for ; i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), ">"); i++ {
				q = append(q, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[i]), ">")))
			}
			i--
			top := d.y
			page := len(d.pages)
			mark := d.cur.Len()
			if d.theme.quoteFill.set {
				d.need(bodySize * 2.8)
				top, page, mark = d.y, len(d.pages), d.cur.Len()
				d.y -= 5
			}
			qw := pdfContentWidth - pdfQuoteIndent
			if d.theme.quoteFill.set {
				qw -= 6
			}
			d.paragraph(parseInline(strings.Join(q, " "), false), bodySize, mLeft+pdfQuoteIndent, qw, nil)
			if len(d.pages) == page {
				if d.theme.quoteFill.set {
					// the box goes behind the text: insert it where the quote began
					d.y -= 4
					after := append([]byte(nil), d.cur.Bytes()[mark:]...)
					d.cur.Truncate(mark)
					d.fillRect(mLeft, d.y, pdfContentWidth, top-d.y, d.theme.quoteFill)
					d.cur.Write(after)
					d.fillRect(mLeft, d.y, 3, top-d.y, d.theme.accent)
				} else {
					d.fillRect(mLeft+2, d.y, 2.5, top-d.y, d.theme.accent)
				}
			}
			d.y -= bodySize * 0.6
		case mdImageRe.MatchString(l):
			flush()
			m := mdImageRe.FindStringSubmatch(l)
			d.image(m[2], m[1], 0, 0)
		case htmlImgRe.MatchString(l):
			flush()
			attrs := map[string]string{}
			for _, a := range htmlAttrRe.FindAllStringSubmatch(l, -1) {
				attrs[strings.ToLower(a[1])] = a[2]
			}
			w, _ := strconv.ParseFloat(strings.TrimSuffix(attrs["width"], "px"), 64)
			h, _ := strconv.ParseFloat(strings.TrimSuffix(attrs["height"], "px"), 64)
			if attrs["src"] != "" {
				d.image(attrs["src"], attrs["alt"], w, h)
			}
		case mdListRe.MatchString(l):
			flush()
			m := mdListRe.FindStringSubmatch(l)
			level := len(strings.ReplaceAll(m[1], "\t", "  ")) / 2
			text := m[3]
			for i+1 < len(lines) && !isBlockStart(lines[i+1]) {
				i++
				text += " " + strings.TrimSpace(lines[i])
			}
			mark := []byte{0x95} // bullet
			if m[2][0] >= '0' && m[2][0] <= '9' {
				mark = []byte(m[2])
			}
			x := mLeft + pdfListIndent*float64(level+1)
			d.paragraph(parseInline(text, false), bodySize, x, pgW-mRight-x, mark)
			d.y -= 1.5
		case strings.HasPrefix(t, "<"):
			flush()
			if m := mdSummaryRe.FindStringSubmatch(t); m != nil {
				d.need(bodySize*1.4 + 30)
				d.paragraph(parseInline(m[1], true), 8.5, mLeft, pdfContentWidth, nil)
			} else if rest := strings.TrimSpace(mdInlineTag.ReplaceAllString(t, "")); rest != "" {
				para = append(para, rest)
			}
		default:
			para = append(para, t)
		}
	}
	flush()
	return d.bytes(created), d.notes
}

// ---------- PDF file ----------

func (d *pdfDoc) bytes(created time.Time) []byte {
	var out bytes.Buffer
	var offsets []int
	obj := func(body string) int {
		offsets = append(offsets, out.Len())
		n := len(offsets)
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", n, body)
		return n
	}
	stream := func(dict string, data []byte) int {
		offsets = append(offsets, out.Len())
		n := len(offsets)
		fmt.Fprintf(&out, "%d 0 obj\n<< %s /Length %d >>\nstream\n", n, dict, len(data))
		out.Write(data)
		out.WriteString("\nendstream\nendobj\n")
		return n
	}
	compress := func(b []byte) []byte {
		var z bytes.Buffer
		zw := zlib.NewWriter(&z)
		zw.Write(b)
		zw.Close()
		return z.Bytes()
	}
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	// 1 catalog, 2 pages: their numbers are fixed, the bodies are written last
	nPages := len(d.pages)
	firstFont := 3
	firstImg := firstFont + len(pdfFontNames)
	// objects are numbered in the order they are written; reserve 1 and 2
	offsets = append(offsets, 0, 0)
	for _, name := range pdfFontNames {
		obj(fmt.Sprintf("<< /Type /Font /Subtype /Type1 /BaseFont /%s /Encoding /WinAnsiEncoding >>", name))
	}
	for _, im := range d.images {
		stream(fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /FlateDecode", im.w, im.h), im.data)
	}
	var fonts, imgs strings.Builder
	for i := range pdfFontNames {
		fmt.Fprintf(&fonts, "/F%d %d 0 R ", i+1, firstFont+i)
	}
	for i := range d.images {
		fmt.Fprintf(&imgs, "/Im%d %d 0 R ", i+1, firstImg+i)
	}
	res := fmt.Sprintf("<< /Font << %s>> /XObject << %s>> >>", fonts.String(), imgs.String())
	var kids []string
	title := toWin(d.title)
	for p, buf := range d.pages {
		// footer
		foot := &bytes.Buffer{}
		pd := &pdfDoc{cur: foot}
		pd.hline(mLeft, pgW-mRight, mBottom-18, d.theme.lines, 0.4)
		left := title
		if max := pdfContentWidth - 80; textWidth(fReg, 7.5, left) > max {
			for len(left) > 0 && textWidth(fReg, 7.5, left) > max-8 {
				left = left[:len(left)-1]
			}
			left = append(left, "..."...)
		}
		pd.drawText(mLeft, mBottom-30, fReg, 7.5, left, d.theme.muted)
		pg := toWin(fmt.Sprintf("page %d of %d", p+1, nPages))
		pd.drawText(pgW-mRight-textWidth(fReg, 7.5, pg), mBottom-30, fReg, 7.5, pg, d.theme.muted)
		content := stream("/Filter /FlateDecode", compress(append(buf.Bytes(), foot.Bytes()...)))
		page := obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources %s /Contents %d 0 R >>", pgW, pgH, res, content))
		kids = append(kids, fmt.Sprintf("%d 0 R", page))
	}
	info := obj(fmt.Sprintf("<< /Title (%s) /Producer (pgTestBuilder) /CreationDate (D:%s) >>",
		pdfEscape(title), created.Format("20060102150405")))
	// catalog and pages
	offsets[0] = out.Len()
	out.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	offsets[1] = out.Len()
	fmt.Fprintf(&out, "2 0 obj\n<< /Type /Pages /Kids [%s] /Count %d >>\nendobj\n", strings.Join(kids, " "), nPages)
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /Info %d 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, info, xref)
	return out.Bytes()
}
