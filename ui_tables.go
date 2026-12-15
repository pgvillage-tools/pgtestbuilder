package main

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// Column widths of the Tables tab; the last column (reason) takes the rest.
var tableColWidths = []float32{22, 220, 90, 40, 40, 150, 70, 0} // Class: room for "Structure only"

const (
	filterAll        = "All tables"
	filterCandidates = "★ Candidates"
	filterUnreached  = "⚠ Not reached"
	sortSuggestion   = "★ first"
	sortName         = "Name"
	sortRows         = "Rows"
	sortReferenced   = "Referenced by"
)

type tablesView struct {
	u           *appUI
	filter      *widget.Entry
	classFilter *widget.Select
	sortBy      *widget.Select
	summary     *widget.Label
	list        *widget.List
	view        []string // table names shown, after filter and sort
	root        fyne.CanvasObject
}

func newTablesView(u *appUI) *tablesView {
	tv := &tablesView{u: u}

	tv.filter = widget.NewEntry()
	tv.filter.SetPlaceHolder("Filter by name, or a pattern: his_% (% or * = any text)")
	tv.filter.OnChanged = func(s string) {
		tv.rebuild()
		if isEasterEgg(s) {
			u.showEasterEgg(func() { tv.filter.SetText("") })
		}
	}

	filters := []string{filterAll, filterCandidates, filterUnreached}
	filters = append(filters, classLabels()...)
	// Callbacks are connected after the list exists: SetSelected already calls them.
	tv.classFilter = widget.NewSelect(filters, nil)
	tv.classFilter.SetSelected(filterAll)

	tv.sortBy = widget.NewSelect([]string{sortSuggestion, sortName, sortRows, sortReferenced}, nil)
	tv.sortBy.SetSelected(sortSuggestion)

	tv.summary = widget.NewLabel("")

	bold := fyne.TextStyle{Bold: true}
	head := func(s string, a fyne.TextAlign) fyne.CanvasObject { return widget.NewLabelWithStyle(s, a, bold) }
	header := container.New(&colsLayout{widths: tableColWidths},
		head("", fyne.TextAlignLeading), head("Table", fyne.TextAlignLeading),
		head("Rows", fyne.TextAlignTrailing), head("In", fyne.TextAlignTrailing),
		head("Out", fyne.TextAlignTrailing), head("Class", fyne.TextAlignLeading),
		head("%", fyne.TextAlignLeading), head("Suggested because", fyne.TextAlignLeading))

	tv.list = widget.NewList(
		func() int { return len(tv.view) },
		tv.newRow,
		tv.updateRow,
	)
	tv.classFilter.OnChanged = func(string) { tv.rebuild() }
	tv.sortBy.OnChanged = func(string) { tv.rebuild() }

	setBtn := widget.NewButton("Set class for shown tables...", tv.setClassShown)
	tools := container.NewBorder(nil, nil, nil,
		container.NewHBox(tv.classFilter, widget.NewLabel("Sort:"), tv.sortBy, setBtn), tv.filter)
	top := container.NewVBox(tools, tv.summary, header, widget.NewSeparator())
	tv.root = container.NewBorder(top, nil, nil, nil, tv.list)
	return tv
}

func (tv *tablesView) newRow() fyne.CanvasObject {
	star := widget.NewLabel("")
	name := widget.NewLabel("")
	name.Truncation = fyne.TextTruncateEllipsis
	rows := widget.NewLabelWithStyle("", fyne.TextAlignTrailing, fyne.TextStyle{})
	in := widget.NewLabelWithStyle("", fyne.TextAlignTrailing, fyne.TextStyle{})
	out := widget.NewLabelWithStyle("", fyne.TextAlignTrailing, fyne.TextStyle{})
	class := widget.NewSelect(classLabels(), nil)
	pct := widget.NewEntry()
	pct.SetPlaceHolder("%")
	pct.Validator = func(s string) error {
		_, err := ParsePercent(s)
		return err
	}
	reason := widget.NewLabel("")
	reason.Truncation = fyne.TextTruncateEllipsis
	return container.New(&colsLayout{widths: tableColWidths}, star, name, rows, in, out, class, pct, reason)
}

func (tv *tablesView) updateRow(id widget.ListItemID, o fyne.CanvasObject) {
	u := tv.u
	if id >= len(tv.view) {
		return
	}
	n := tv.view[id]
	t, s, ch := u.cat.Tables[n], u.sugg[n], u.choices[n]
	objs := o.(*fyne.Container).Objects

	star := ""
	if s.Candidate {
		star = "★"
	}
	objs[0].(*widget.Label).SetText(star)
	objs[1].(*widget.Label).SetText(n)
	objs[2].(*widget.Label).SetText(t.RowsText())
	objs[3].(*widget.Label).SetText(fmt.Sprint(len(u.graph.Referrers(n))))
	objs[4].(*widget.Label).SetText(fmt.Sprint(len(u.graph.Parents(n))))

	// Rows are reused: switch the callbacks off while filling in the values.
	class := objs[5].(*widget.Select)
	class.OnChanged = nil
	class.SetSelected(ch.Class.Label())
	class.OnChanged = func(label string) { tv.setClass(n, classFromLabel(label)) }

	pct := objs[6].(*widget.Entry)
	pct.OnChanged = nil
	if ch.Class == ClassDriving {
		pct.SetText(fmtPercent(ch.Percent))
		pct.Enable()
	} else {
		pct.SetText("")
		pct.Disable()
	}
	pct.OnChanged = func(text string) { tv.setPercent(n, text) }

	reason := s.Reason
	if ch.Class != s.Class && !(s.Candidate && ch.Class == ClassDriving) {
		reason = "changed by you (suggested: " + s.Class.Label() + ") · " + reason
	}
	if u.unreached()[n] {
		reason = unreachedNote + " · " + reason
	}
	objs[7].(*widget.Label).SetText(reason)
}

// unreachedNote leads the reason of a table that will get no rows.
const unreachedNote = "⚠ not reached from a driving table: will get 0 rows (Full, Driving, Structure only or Ignore?)"

// unreached: the tables no selected row can reach with the current classes
// (worked out again after every change, see markDirty).
func (u *appUI) unreached() map[string]bool {
	if !u.reachDone {
		u.reachCache, u.reachDone = nil, true
		if u.cat != nil && u.graph != nil && u.choices != nil {
			u.reachCache = Unreached(u.cat, u.graph, u.choices)
		}
	}
	return u.reachCache
}

func (tv *tablesView) setClass(name string, c Class) {
	ch := tv.u.choices[name]
	if ch == nil || ch.Class == c {
		return
	}
	dlogf("action", name, "class %s -> %s", ch.Class, c)
	if !ch.Class.CopiesRows() && c.CopiesRows() && tv.u.prof != nil && tv.u.prof.DetectedAt != nil {
		tv.u.log("Table " + name + " is copied now: run Detect again to check its content (tables without rows are not sampled)")
	}
	ch.Class = c
	if c == ClassDriving && ch.Percent == 0 {
		ch.Percent = defaultPercent
	}
	tv.u.markDirty()
	tv.rebuild()
}

func (tv *tablesView) setPercent(name, text string) {
	ch := tv.u.choices[name]
	if ch == nil {
		return
	}
	if v, err := ParsePercent(text); err == nil && v != ch.Percent {
		ch.Percent = v
		tv.u.markDirty()
		tv.updateSummary()
	}
}

// rebuild applies filter and sort and refreshes the list and summary.
func (tv *tablesView) rebuild() {
	u := tv.u
	if tv.list == nil {
		return // still being built
	}
	tv.view = tv.view[:0]
	if u.cat == nil || u.choices == nil {
		tv.list.Refresh()
		tv.updateSummary()
		return
	}
	match := nameFilter(tv.filter.Text)
	for _, n := range u.cat.Names {
		if !match(n) {
			continue
		}
		switch tv.classFilter.Selected {
		case filterAll, "":
		case filterCandidates:
			if !u.sugg[n].Candidate {
				continue
			}
		case filterUnreached:
			if !u.unreached()[n] {
				continue
			}
		default:
			if u.choices[n].Class != classFromLabel(tv.classFilter.Selected) {
				continue
			}
		}
		tv.view = append(tv.view, n)
	}

	tables, sugg := u.cat.Tables, u.sugg
	sort.SliceStable(tv.view, func(i, j int) bool {
		a, b := tv.view[i], tv.view[j]
		switch tv.sortBy.Selected {
		case sortRows:
			return tables[a].Rows > tables[b].Rows
		case sortReferenced:
			return sugg[a].Rank > sugg[b].Rank
		case sortName:
			return a < b
		default: // ★ candidates first, strongest first; then the rest by name
			if sugg[a].Candidate != sugg[b].Candidate {
				return sugg[a].Candidate
			}
			if sugg[a].Candidate && sugg[a].Rank != sugg[b].Rank {
				return sugg[a].Rank > sugg[b].Rank
			}
			return a < b
		}
	})
	tv.list.Refresh()
	tv.updateSummary()
}

func (tv *tablesView) updateSummary() {
	u := tv.u
	if u.cat == nil || u.choices == nil {
		tv.summary.SetText("")
		return
	}
	count := map[Class]int{}
	cand := 0
	var driving []string
	for _, n := range u.cat.Names {
		ch := u.choices[n]
		count[ch.Class]++
		if u.sugg[n].Candidate {
			cand++
		}
		if ch.Class == ClassDriving {
			driving = append(driving, fmt.Sprintf("%s %s%%", n, fmtPercent(ch.Percent)))
		}
	}
	text := fmt.Sprintf("%d tables:  %d Full · %d Driving · %d Follow · %d Parent only · %d Structure only · %d Ignore   (%d ★ candidates, small = up to %s rows)",
		len(u.cat.Names), count[ClassFull], count[ClassDriving], count[ClassFollow], count[ClassParent], count[ClassStructure], count[ClassIgnore],
		cand, fmtCount(SmallLimit(u.cat)))
	if len(driving) > 0 {
		text += "\nDriving: " + strings.Join(driving, ", ")
		if n := len(u.unreached()); n > 0 {
			text += fmt.Sprintf("   ·   ⚠ %d Follow / Parent only tables not reached from a driving table: 0 rows (filter \"%s\")", n, filterUnreached)
		}
	} else {
		text += "\nNo driving table chosen yet: pick one or more ★ candidates and set Class to Driving."
	}
	tv.summary.SetText(text)
}

// ---------------------------------------------------------------- layout

// colsLayout places objects in columns of fixed width. A column with width 0
// is flexible and gets the remaining space (the last column when none is 0).
// Every object is centred vertically.
type colsLayout struct{ widths []float32 }

func (l *colsLayout) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	pad := theme.Padding()
	flexAt := len(objs) - 1
	fixed := float32(0)
	for i := range objs {
		if l.width(i) == 0 && flexAt == len(objs)-1 && i < len(objs)-1 {
			flexAt = i
		}
	}
	for i := range objs {
		if i != flexAt {
			fixed += l.width(i)
		}
	}
	flex := max(size.Width-fixed-pad*float32(len(objs)-1), 0)
	x := float32(0)
	for i, o := range objs {
		w := l.width(i)
		if i == flexAt {
			w = flex
		}
		h := min(o.MinSize().Height, size.Height)
		o.Resize(fyne.NewSize(w, h))
		o.Move(fyne.NewPos(x, (size.Height-h)/2))
		x += w + pad
	}
}

func (l *colsLayout) MinSize(objs []fyne.CanvasObject) fyne.Size {
	pad := theme.Padding()
	var w, h float32
	for i, o := range objs {
		cw := l.width(i)
		if cw == 0 {
			cw = 120
		}
		w += cw + pad
		h = max(h, o.MinSize().Height)
	}
	return fyne.NewSize(w, h)
}

func (l *colsLayout) width(i int) float32 {
	if i < len(l.widths) {
		return l.widths[i]
	}
	return 0
}

// nameFilter: a piece of the name, or with % or * a pattern for the whole name
// (his_% = every table starting with his_; _ is an ordinary character).
// Case is ignored.
func nameFilter(text string) func(string) bool {
	f := strings.ToLower(strings.TrimSpace(text))
	if f == "" {
		return func(string) bool { return true }
	}
	if !strings.ContainsAny(f, "%*") {
		return func(n string) bool { return strings.Contains(strings.ToLower(n), f) }
	}
	q := regexp.QuoteMeta(f)
	q = strings.NewReplacer(`%`, `.*`, `\*`, `.*`).Replace(q)
	re := regexp.MustCompile("^(?s)" + q + "$")
	return func(n string) bool { return re.MatchString(strings.ToLower(n)) }
}

// setClassShown gives every table in the list (after filter) the same class,
// e.g. Ignore for all his_% tables, after a confirmation.
func (tv *tablesView) setClassShown() {
	u := tv.u
	if u.cat == nil || u.choices == nil || len(tv.view) == 0 {
		dialog.ShowInformation("Set class", "No tables in the list: change the filter first.", u.w)
		return
	}
	names := append([]string(nil), tv.view...)
	class := widget.NewSelect(classLabels(), nil)
	class.SetSelected(ClassIgnore.Label())
	pct := widget.NewEntry()
	pct.SetText(fmtPercent(defaultPercent))
	pct.Validator = func(s string) error {
		_, err := ParsePercent(s)
		return err
	}
	pct.Disable()
	class.OnChanged = func(l string) {
		if classFromLabel(l) == ClassDriving {
			pct.Enable()
		} else {
			pct.Disable()
		}
	}
	what := fmt.Sprintf("%d tables", len(names))
	if f := strings.TrimSpace(tv.filter.Text); f != "" {
		what += " matching " + f
	}
	items := []*widget.FormItem{
		widget.NewFormItem("Tables", widget.NewLabel(what+" (as shown in the list)")),
		widget.NewFormItem("Class", class),
		widget.NewFormItem("% (Driving)", pct),
	}
	d := dialog.NewForm("Set class for shown tables", "Set", "Cancel", items, func(ok bool) {
		if !ok {
			return
		}
		c := classFromLabel(class.Selected)
		p := 0.0
		if c == ClassDriving {
			v, err := ParsePercent(pct.Text)
			if err != nil {
				dialog.ShowError(err, u.w)
				return
			}
			p = v
		}
		changed, unignored := 0, 0
		for _, n := range names {
			ch := u.choices[n]
			if ch == nil {
				continue
			}
			if ch.Class == c && (c != ClassDriving || ch.Percent == p) {
				continue
			}
			if !ch.Class.CopiesRows() && c.CopiesRows() {
				unignored++
			}
			ch.Class = c
			if c == ClassDriving {
				ch.Percent = p
			}
			changed++
		}
		label := c.Label()
		if c == ClassDriving {
			label += " " + fmtPercent(p) + "%"
		}
		u.log(fmt.Sprintf("Class %s set for %d of %d tables (%s)", label, changed, len(names), what))
		if unignored > 0 && u.prof != nil && u.prof.DetectedAt != nil {
			u.log(fmt.Sprintf("%d of them had no rows (Ignore or Structure only) and are copied now: run Detect again to check their content", unignored))
		}
		if changed > 0 {
			u.markDirty()
		}
		tv.rebuild()
	}, u.w)
	d.Resize(fyne.NewSize(460, 220))
	d.Show()
}
