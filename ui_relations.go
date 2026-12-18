package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
)

var (
	fkColWidths  = []float32{60, 260, 0, 80, 95, 230}
	vfkColWidths = []float32{220, 0, 220, 100, 120, 60, 70}
	sugColWidths = []float32{0, 80, 80}
)

type relationsView struct {
	u        *appUI
	filter   *widget.Entry
	fkList   *widget.List
	fkView   []*FK
	fkInfo   *widget.Label
	vList    *widget.List
	vView    []*VirtualFK
	vInfo    *widget.Label
	sugBtn   *widget.Button
	addBtn   *widget.Button
	checkBtn *widget.Button
	root     fyne.CanvasObject
}

func newRelationsView(u *appUI) *relationsView {
	rv := &relationsView{u: u}
	bold := fyne.TextStyle{Bold: true}
	head := func(s string) fyne.CanvasObject { return widget.NewLabelWithStyle(s, fyne.TextAlignLeading, bold) }

	rv.filter = widget.NewEntry()
	rv.filter.SetPlaceHolder("Filter by table or name")
	rv.filter.OnChanged = func(string) { rv.rebuild() }

	// --- real foreign keys
	rv.fkInfo = widget.NewLabel("")
	fkHeader := container.New(&colsLayout{widths: fkColWidths},
		head("Follow"), head("Name"), head("Relationship"), head("Required"), head("On delete"), head("Notes"))
	rv.fkList = widget.NewList(
		func() int { return len(rv.fkView) },
		func() fyne.CanvasObject {
			name := widget.NewLabel("")
			name.Truncation = fyne.TextTruncateEllipsis
			rel := widget.NewLabel("")
			rel.Truncation = fyne.TextTruncateEllipsis
			notes := widget.NewLabel("")
			notes.Truncation = fyne.TextTruncateEllipsis
			return container.New(&colsLayout{widths: fkColWidths},
				widget.NewCheck("", nil), name, rel, widget.NewLabel(""), widget.NewLabel(""), notes)
		},
		rv.updateFK,
	)
	fkTop := container.NewVBox(widget.NewLabelWithStyle("Foreign keys", fyne.TextAlignLeading, bold), rv.fkInfo, fkHeader, widget.NewSeparator())
	fkPart := container.NewBorder(fkTop, nil, nil, nil, rv.fkList)

	// --- virtual foreign keys
	rv.vInfo = widget.NewLabel("")
	rv.addBtn = widget.NewButton("Add...", func() { rv.showEditor(nil) })
	rv.sugBtn = widget.NewButton("Suggestions...", rv.showSuggestions)
	rv.checkBtn = widget.NewButton("Count orphans", func() { rv.countOrphans(u.prof.VirtualFKs, false) })
	vHeader := container.New(&colsLayout{widths: vfkColWidths},
		head("Name"), head("Relationship"), head("Condition"), head("Orphans"), head("Orphan rows"), head(""), head(""))
	rv.vList = widget.NewList(
		func() int { return len(rv.vView) },
		func() fyne.CanvasObject {
			labels := make([]fyne.CanvasObject, 5)
			for i := range labels {
				l := widget.NewLabel("")
				l.Truncation = fyne.TextTruncateEllipsis
				labels[i] = l
			}
			return container.New(&colsLayout{widths: vfkColWidths},
				append(labels, widget.NewButton("Edit", nil), widget.NewButton("Delete", nil))...)
		},
		rv.updateVFK,
	)
	vTools := container.NewHBox(widget.NewLabelWithStyle("Virtual foreign keys", fyne.TextAlignLeading, bold),
		layout.NewSpacer(), rv.addBtn, rv.sugBtn, rv.checkBtn)
	vTop := container.NewVBox(vTools, rv.vInfo, vHeader, widget.NewSeparator())
	vPart := container.NewBorder(vTop, nil, nil, nil, rv.vList)

	split := container.NewVSplit(fkPart, vPart)
	split.Offset = 0.55
	rv.root = container.NewBorder(rv.filter, nil, nil, nil, split)
	rv.setEnabled(false)
	return rv
}

func (rv *relationsView) setEnabled(on bool) {
	for _, b := range []*widget.Button{rv.addBtn, rv.sugBtn, rv.checkBtn} {
		if on {
			b.Enable()
		} else {
			b.Disable()
		}
	}
}

func relText(child string, childCols []string, parent string, parentCols []string) string {
	return fmt.Sprintf("%s(%s) → %s(%s)", child, strings.Join(childCols, ", "), parent, strings.Join(parentCols, ", "))
}

func (rv *relationsView) rebuild() {
	u := rv.u
	if rv.fkList == nil || rv.vList == nil {
		return
	}
	rv.fkView, rv.vView = rv.fkView[:0], rv.vView[:0]
	if u.cat == nil || u.prof == nil {
		rv.fkList.Refresh()
		rv.vList.Refresh()
		return
	}
	rv.setEnabled(true)
	f := strings.ToLower(strings.TrimSpace(rv.filter.Text))
	match := func(s ...string) bool {
		if f == "" {
			return true
		}
		for _, x := range s {
			if strings.Contains(strings.ToLower(x), f) {
				return true
			}
		}
		return false
	}

	skip := u.doNotFollow()
	followed, external := 0, 0
	for _, fk := range u.cat.FKs {
		switch {
		case !u.cat.Internal(fk):
			external++
		case !skip[fk.Name]:
			followed++
		}
		if match(fk.Name, fk.Child, fk.Parent) {
			rv.fkView = append(rv.fkView, fk)
		}
	}
	info := fmt.Sprintf("%d foreign keys: %d followed, %d not followed", len(u.cat.FKs), followed, len(u.cat.FKs)-followed-external)
	if external > 0 {
		info += fmt.Sprintf(", %d to other schemas (ignored)", external)
	}
	rv.fkInfo.SetText(info + ".  Untick Follow: no child rows are selected through that foreign key. " +
		"Parents it needs are still copied, because the foreign key is created in the target.")

	for i := range u.prof.VirtualFKs {
		v := &u.prof.VirtualFKs[i]
		if match(v.Name, v.Child, v.Parent) {
			rv.vView = append(rv.vView, v)
		}
	}
	rv.updateSugBtn()
	rv.vInfo.SetText(fmt.Sprintf("%d virtual foreign keys. They are used to select rows like real ones, but are not created in the target.",
		len(u.prof.VirtualFKs)))

	rv.fkList.Refresh()
	rv.vList.Refresh()
}

func (u *appUI) doNotFollow() map[string]bool {
	m := map[string]bool{}
	if u.prof != nil {
		for _, n := range u.prof.DoNotFollow {
			m[n] = true
		}
	}
	return m
}

func (rv *relationsView) updateFK(id widget.ListItemID, o fyne.CanvasObject) {
	if id >= len(rv.fkView) {
		return
	}
	u, fk := rv.u, rv.fkView[id]
	objs := o.(*fyne.Container).Objects
	external := !u.cat.Internal(fk)

	check := objs[0].(*widget.Check)
	check.OnChanged = nil
	parentOnly := !external && u.classOf(fk.Child) == ClassParent
	structOnly := !external && (u.classOf(fk.Child) == ClassStructure || u.classOf(fk.Parent) == ClassStructure)
	check.SetChecked(!external && !parentOnly && !structOnly && !u.doNotFollow()[fk.Name])
	if external || parentOnly || structOnly {
		check.Disable()
	} else {
		check.Enable()
	}
	name := fk.Name
	check.OnChanged = func(on bool) { rv.setFollow(name, on) }

	parent := fk.Parent
	if external {
		parent = fk.ParentSchema + "." + fk.Parent
	}
	objs[1].(*widget.Label).SetText(fk.Name)
	objs[2].(*widget.Label).SetText(relText(fk.Child, fk.ChildCols, parent, fk.ParentCols))
	req := "optional"
	if fk.Required {
		req = "required"
	}
	objs[3].(*widget.Label).SetText(req)
	objs[4].(*widget.Label).SetText(fk.OnDelete)

	var notes []string
	if external {
		notes = append(notes, "outside the schema: ignored")
	}
	if parentOnly {
		notes = append(notes, "not followed (parent only)")
	}
	if structOnly {
		if u.classOf(fk.Parent) == ClassStructure && u.classOf(fk.Child).CopiesRows() {
			notes = append(notes, "not followed (Structure only): created NOT VALID")
		} else {
			notes = append(notes, "not followed (Structure only)")
		}
	}
	if fk.Self() {
		notes = append(notes, "self reference")
	}
	if len(fk.ChildCols) > 1 {
		notes = append(notes, "composite")
	}
	if t := u.cat.Tables[fk.Parent]; t != nil && !external && !sameSet(t.PK, fk.ParentCols) {
		notes = append(notes, "to a unique key")
	}
	if !fk.Enforced {
		notes = append(notes, "NOT ENFORCED")
	}
	if fk.Deferrable {
		notes = append(notes, "deferrable")
	}
	if fk.Temporal {
		notes = append(notes, "temporal (PERIOD)")
	}
	objs[5].(*widget.Label).SetText(strings.Join(notes, ", "))
}

func (rv *relationsView) setFollow(name string, follow bool) {
	p := rv.u.prof
	var list []string
	for _, n := range p.DoNotFollow {
		if n != name {
			list = append(list, n)
		}
	}
	if !follow {
		list = append(list, name)
		sort.Strings(list)
	}
	if list == nil {
		list = []string{}
	}
	p.DoNotFollow = list
	if follow {
		rv.u.log("Foreign key " + name + " is followed again")
	} else {
		rv.u.log("Foreign key " + name + " is not followed when selecting rows")
	}
	rv.u.relationshipsChanged()
}

func (rv *relationsView) updateVFK(id widget.ListItemID, o fyne.CanvasObject) {
	if id >= len(rv.vView) {
		return
	}
	u, v := rv.u, rv.vView[id]
	objs := o.(*fyne.Container).Objects
	objs[0].(*widget.Label).SetText(v.Name)
	objs[1].(*widget.Label).SetText(relText(v.Child, v.ChildColumns, v.Parent, v.ParentColumns))
	objs[2].(*widget.Label).SetText(v.Condition)
	orph := orphanLabel(v.Orphans)
	if u.classOf(v.Child) == ClassParent {
		orph += "; not followed (parent only)"
	}
	if u.classOf(v.Child) == ClassStructure || u.classOf(v.Parent) == ClassStructure {
		orph += "; not followed (Structure only)"
	}
	objs[3].(*widget.Label).SetText(orph)
	count := "not counted"
	if r, ok := u.orphans[v.Name]; ok {
		count = r.String()
	}
	if is := ValidateVirtualFK(u.cat, *v, u.prof.VirtualFKs, v.Name); is.HasError() {
		count = "✗ " + is[0].Msg
	}
	objs[4].(*widget.Label).SetText(count)
	name := v.Name
	objs[5].(*widget.Button).OnTapped = func() { rv.showEditor(u.findVFK(name)) }
	objs[6].(*widget.Button).OnTapped = func() { rv.deleteVFK(name) }
}

// classOf: the class chosen for a table ("" when unknown).
func (u *appUI) classOf(table string) Class {
	if ch := u.choices[table]; ch != nil {
		return ch.Class
	}
	return ""
}

func (u *appUI) findVFK(name string) *VirtualFK {
	for i := range u.prof.VirtualFKs {
		if u.prof.VirtualFKs[i].Name == name {
			return &u.prof.VirtualFKs[i]
		}
	}
	return nil
}

func (rv *relationsView) deleteVFK(name string) {
	dialog.ShowConfirm("Delete virtual foreign key", fmt.Sprintf("Delete virtual foreign key %q?", name), func(ok bool) {
		if !ok {
			return
		}
		u := rv.u
		var list []VirtualFK
		for _, v := range u.prof.VirtualFKs {
			if v.Name != name {
				list = append(list, v)
			}
		}
		if list == nil {
			list = []VirtualFK{}
		}
		u.prof.VirtualFKs = list
		delete(u.orphans, name)
		u.log("Deleted virtual foreign key " + name)
		u.relationshipsChanged()
	}, rv.u.w)
}

// ---------------------------------------------------------------- editor

// showEditor adds (old == nil) or edits a virtual FK.
func (rv *relationsView) showEditor(old *VirtualFK) {
	u := rv.u
	v := VirtualFK{Orphans: OrphansLeaveOut}
	oldName := ""
	if old != nil {
		v, oldName = *old, old.Name
	}

	name := entry(v.Name)
	childCols := entry(strings.Join(v.ChildColumns, ", "))
	parentCols := entry(strings.Join(v.ParentColumns, ", "))
	childCols.SetPlaceHolder("e.g. customer_id")
	parentCols.SetPlaceHolder("e.g. id")
	cond := entry(v.Condition)
	cond.SetPlaceHolder("optional, e.g. entity_type = 'customer'")
	childHint := widget.NewLabel("")
	parentHint := widget.NewLabel("")

	orphans := widget.NewSelect(orphanLabels(), nil)
	orphans.SetSelected(orphanLabel(v.Orphans))

	child := widget.NewSelect(u.cat.Names, nil)
	parent := widget.NewSelect(u.cat.Names, nil)
	child.OnChanged = func(t string) {
		childHint.SetText("Columns: " + columnList(u.cat.Tables[t]))
		if strings.TrimSpace(name.Text) == "" && parent.Selected != "" {
			name.SetText(fmt.Sprintf("%s_%s_vfk", t, parent.Selected))
		}
	}
	parent.OnChanged = func(t string) {
		tb := u.cat.Tables[t]
		var keys []string
		for _, k := range tb.UniqueKeys {
			keys = append(keys, "("+strings.Join(k, ", ")+")")
		}
		if len(keys) == 0 {
			keys = []string{"none"}
		}
		parentHint.SetText("Unique keys: " + strings.Join(keys, " · ") + "\nColumns: " + columnList(tb))
		if strings.TrimSpace(parentCols.Text) == "" && len(tb.PK) > 0 {
			parentCols.SetText(strings.Join(tb.PK, ", "))
		}
		if strings.TrimSpace(name.Text) == "" && child.Selected != "" {
			name.SetText(fmt.Sprintf("%s_%s_vfk", child.Selected, t))
		}
	}
	if v.Child != "" {
		child.SetSelected(v.Child)
	}
	if v.Parent != "" {
		parent.SetSelected(v.Parent)
	}

	items := []*widget.FormItem{
		widget.NewFormItem("Name", name),
		widget.NewFormItem("Child table", child),
		widget.NewFormItem("Child columns", childCols),
		widget.NewFormItem("", container.NewHScroll(childHint)),
		widget.NewFormItem("Parent table", parent),
		widget.NewFormItem("Parent columns", parentCols),
		widget.NewFormItem("", container.NewHScroll(parentHint)),
		widget.NewFormItem("Condition", cond),
		widget.NewFormItem("Orphan rows", orphans),
	}
	title := "Add virtual foreign key"
	if old != nil {
		title = "Edit virtual foreign key"
	}

	var d *dialog.FormDialog
	d = dialog.NewForm(title, "Save", "Cancel", items, func(ok bool) {
		if !ok {
			return
		}
		nv := VirtualFK{
			Name:          strings.TrimSpace(name.Text),
			Child:         child.Selected,
			ChildColumns:  SplitColumns(childCols.Text),
			Parent:        parent.Selected,
			ParentColumns: SplitColumns(parentCols.Text),
			Condition:     strings.TrimSpace(cond.Text),
			Orphans:       orphanFromLabel(orphans.Selected),
		}
		is := ValidateVirtualFK(u.cat, nv, u.prof.VirtualFKs, oldName)
		switch {
		case is.HasError():
			e := dialog.NewError(fmt.Errorf("%s", is.String()), u.w)
			e.SetOnClosed(d.Show) // back to the editor, values kept
			e.Show()
		case len(is) > 0:
			dialog.ShowConfirm("Save anyway?", is.String()+"\n\nSave this virtual foreign key anyway?", func(yes bool) {
				if yes {
					rv.saveVFK(nv, oldName)
				} else {
					d.Show()
				}
			}, u.w)
		default:
			rv.saveVFK(nv, oldName)
		}
	}, u.w)
	d.Resize(fyne.NewSize(640, 600))
	d.Show()
}

func columnList(t *Table) string {
	if t == nil {
		return ""
	}
	parts := make([]string, len(t.Columns))
	for i, c := range t.Columns {
		parts[i] = c.Name + " " + c.Type
	}
	return strings.Join(parts, ", ")
}

func (rv *relationsView) saveVFK(v VirtualFK, oldName string) {
	u := rv.u
	if oldName == "" {
		u.prof.VirtualFKs = append(u.prof.VirtualFKs, v)
		u.log("Added virtual foreign key " + v.Name + ": " + relText(v.Child, v.ChildColumns, v.Parent, v.ParentColumns))
	} else {
		if p := u.findVFK(oldName); p != nil {
			*p = v
		}
		delete(u.orphans, oldName)
		u.log("Changed virtual foreign key " + v.Name)
	}
	u.relationshipsChanged()
	rv.countOrphans([]VirtualFK{v}, true)
}

// ---------------------------------------------------------------- orphans

// countOrphans counts orphans for the given virtual FKs on the source.
// With showErrors a failing count (e.g. a typo in the condition) opens an error dialog.
func (rv *relationsView) countOrphans(list []VirtualFK, showErrors bool) {
	u := rv.u
	if len(list) == 0 {
		return
	}
	vs := append([]VirtualFK(nil), list...)
	src, cat := u.src, u.cat
	rv.checkBtn.Disable()
	u.status.SetText("Counting orphans...")

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		conn, err := connect(ctx, src)
		if err != nil {
			fyne.Do(func() {
				rv.checkBtn.Enable()
				u.status.SetText("Ready")
				u.log("Counting orphans failed: " + err.Error())
				dialog.ShowError(err, u.w)
			})
			return
		}
		defer conn.Close(context.Background())
		for i, v := range vs {
			fyne.Do(func() { u.status.SetText(fmt.Sprintf("Counting orphans %d/%d: %s", i+1, len(vs), v.Name)) })
			r := CountOrphans(ctx, conn, cat, v)
			fyne.Do(func() {
				u.orphans[v.Name] = r
				if r.Err != nil {
					u.log(fmt.Sprintf("Orphans %s: %v", v.Name, r.Err))
					if showErrors {
						dialog.ShowError(fmt.Errorf("counting orphans for %s failed:\n%w", v.Name, r.Err), u.w)
					}
				} else {
					u.log(fmt.Sprintf("Orphans %s: %s child rows point to nothing (%s)", v.Name, r.String(), orphanLabel(v.Orphans)))
				}
				rv.vList.Refresh()
			})
		}
		fyne.Do(func() {
			rv.checkBtn.Enable()
			u.status.SetText("Ready")
		})
	}()
}

// ---------------------------------------------------------------- suggestions

// suggestions gives the virtual FK suggestions to show. Suggestions with a
// table of class Ignore are left out (that table is not copied, so the
// relationship does nothing); they are not rejected, so they come back when
// the table is set to another class.
func (u *appUI) suggestions() (shown []VFKSuggestion, ignored int) {
	if u.cat == nil || u.prof == nil {
		return nil, 0
	}
	for _, s := range SuggestVirtualFKs(u.cat, u.prof.VirtualFKs, u.prof.Rejected) {
		if u.tableGetsNoRows(s.V.Child) || u.tableGetsNoRows(s.V.Parent) {
			ignored++
			continue
		}
		shown = append(shown, s)
	}
	return shown, ignored
}

// updateSugBtn shows the number of suggestions on the button (table classes
// change it, so it is also called on every change).
func (rv *relationsView) updateSugBtn() {
	if rv == nil || rv.sugBtn == nil {
		return
	}
	n, _ := rv.u.suggestions()
	rv.sugBtn.SetText(fmt.Sprintf("Suggestions (%d)...", len(n)))
}

func ignoredSugText(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(" %d suggestion(s) with a table without rows (Ignore or Structure only) are not shown; "+
		"they come back when you give the table another class.", n)
}

func (rv *relationsView) showSuggestions() {
	u := rv.u
	sugs, ignoredSugs := u.suggestions()
	if len(sugs) == 0 {
		msg := "No suggestions: every column that looks like a reference (…_id, …_code) is already part of a foreign key."
		if ignoredSugs > 0 {
			msg = "No suggestions for the tables that are copied." + ignoredSugText(ignoredSugs)
		}
		if len(u.prof.Rejected) == 0 {
			dialog.ShowInformation("Suggestions", msg, u.w)
			return
		}
		dialog.ShowConfirm("Suggestions",
			msg+fmt.Sprintf("\n\nYou rejected %d suggestion(s) earlier. Show them again?", len(u.prof.Rejected)),
			func(yes bool) {
				if yes {
					u.prof.Rejected = []string{}
					u.markDirty()
					rv.rebuild()
					rv.showSuggestions()
				}
			}, u.w)
		return
	}

	var accepted []VirtualFK
	changed := false
	var list *widget.List
	info := widget.NewLabel("")
	info.Wrapping = fyne.TextWrapWord
	setInfo := func() {
		info.SetText(fmt.Sprintf("%d suggestion(s) based on column names. Accepted ones become virtual foreign keys; rejected ones are remembered in the profile.", len(sugs)) +
			ignoredSugText(ignoredSugs))
	}
	setInfo()
	remove := func(i int) {
		sugs = append(sugs[:i], sugs[i+1:]...)
		changed = true
		setInfo()
		list.Refresh()
	}
	accept := func(i int) {
		if i >= len(sugs) {
			return
		}
		v := sugs[i].V
		if is := ValidateVirtualFK(u.cat, v, u.prof.VirtualFKs, ""); is.HasError() {
			dialog.ShowError(fmt.Errorf("%s", is.String()), u.w)
			return
		}
		u.prof.VirtualFKs = append(u.prof.VirtualFKs, v)
		accepted = append(accepted, v)
		u.log("Accepted suggestion: " + relText(v.Child, v.ChildColumns, v.Parent, v.ParentColumns))
		remove(i)
	}
	reject := func(i int) {
		if i >= len(sugs) {
			return
		}
		u.prof.Rejected = append(u.prof.Rejected, sugs[i].Key)
		u.log("Rejected suggestion: " + sugs[i].Key)
		remove(i)
	}

	list = widget.NewList(
		func() int { return len(sugs) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return container.New(&colsLayout{widths: sugColWidths}, l,
				widget.NewButton("Accept", nil), widget.NewButton("Reject", nil))
		},
		func(id widget.ListItemID, o fyne.CanvasObject) {
			if id >= len(sugs) {
				return
			}
			s := sugs[id]
			objs := o.(*fyne.Container).Objects
			objs[0].(*widget.Label).SetText(relText(s.V.Child, s.V.ChildColumns, s.V.Parent, s.V.ParentColumns))
			objs[1].(*widget.Button).OnTapped = func() { accept(id) }
			objs[2].(*widget.Button).OnTapped = func() { reject(id) }
		},
	)
	acceptAll := widget.NewButton("Accept all", func() {
		for len(sugs) > 0 {
			before := len(sugs)
			accept(0)
			if len(sugs) == before {
				break // validation error shown
			}
		}
	})
	top := container.NewVBox(info, container.NewHBox(layout.NewSpacer(), acceptAll), widget.NewSeparator())
	d := dialog.NewCustom("Virtual foreign key suggestions", "Close", container.NewBorder(top, nil, nil, nil, list), u.w)
	d.SetOnClosed(func() {
		if changed {
			u.relationshipsChanged()
		}
		if len(accepted) > 0 {
			rv.countOrphans(accepted, false)
		}
	})
	d.Resize(fyne.NewSize(900, 560))
	d.Show()
}
