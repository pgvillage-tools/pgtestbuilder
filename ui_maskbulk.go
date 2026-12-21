package main

import (
	"fmt"
	"reflect"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

// Bulk actions of the Masking tab (1.4.2): Set method, Reset to suggestions and
// No masking. They act on the columns the list shows (the filter plus "Only
// sensitive-looking or with a rule"), leave out tables without rows (Ignore,
// Structure only), and ask for a confirmation first.

// shownMaskColumns: the columns in the list, without those of ignored tables.
func (u *appUI) shownMaskColumns() []*ColInfo {
	if u.mask == nil {
		return nil
	}
	var out []*ColInfo
	for _, ci := range u.mask.view {
		if !u.tableGetsNoRows(ci.Table) {
			out = append(out, ci)
		}
	}
	return out
}

// nameList: up to max names, then "and N more".
func nameList(names []string, max int) string {
	if len(names) <= max {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:max], ", ") + fmt.Sprintf(" and %d more", len(names)-max)
}

func (u *appUI) maskBulkConfirm(title, text, ok string, run func()) {
	lbl := widget.NewLabel(text)
	lbl.Wrapping = fyne.TextWrapWord
	d := dialog.NewCustomConfirm(title, ok, "Cancel", lbl, func(yes bool) {
		if yes {
			run()
		}
	}, u.w)
	d.Resize(fyne.NewSize(620, 0))
	d.Show()
}

// afterMaskBulk: profile dirty, Masking tab refreshed.
func (u *appUI) afterMaskBulk() {
	u.markDirty() // also rebuilds the Masking list
}

// maskReset is what Reset to suggestions would do to a list of columns.
type maskReset struct {
	set                        map[string]ColumnRule // new rule per column
	changed, removed, unmasked []string              // unmasked: removed, but sensitive-looking (no method fits)
	same                       int
}

// planMaskReset: every column gets the policy's suggestion; a column that is
// not sensitive-looking, or has no fitting method, loses its rule.
func planMaskReset(cat *Catalog, pol *MaskPolicy, cols []*ColInfo, rules map[string]ColumnRule) maskReset {
	r := maskReset{set: map[string]ColumnRule{}}
	for _, ci := range cols {
		id := ci.ID()
		cur, has := rules[id]
		var want ColumnRule
		ok := false
		if ci.Category != "" {
			want, ok = suggestRule(cat, pol, ci)
		}
		switch {
		case ok && has && reflect.DeepEqual(cur, want):
			r.same++
		case ok:
			r.set[id] = want
			r.changed = append(r.changed, id)
		case has:
			r.removed = append(r.removed, id)
			if ci.Category != "" {
				r.unmasked = append(r.unmasked, id)
			}
		default:
			r.same++
		}
	}
	return r
}

// onResetMaskRules: the shown columns get the policy's suggestion, own choices
// overwritten. Not sensitive-looking, or no fitting method: the rule is removed.
func (u *appUI) onResetMaskRules() {
	if u.cols == nil || u.policy == nil {
		return
	}
	cols := u.shownMaskColumns()
	if len(cols) == 0 {
		dialog.ShowInformation("Reset to suggestions", "No columns in the list (outside ignored tables).\nClear the filter to reset every column.", u.w)
		return
	}
	plan := planMaskReset(u.cat, u.policy, cols, u.prof.ColumnRules)
	changed, removed, unmasked, same := plan.changed, plan.removed, plan.unmasked, plan.same
	if len(changed)+len(removed) == 0 {
		dialog.ShowInformation("Reset to suggestions", fmt.Sprintf("The %d shown columns already have the policy's suggestion. Nothing to change.", len(cols)), u.w)
		return
	}
	text := fmt.Sprintf("Reset %d shown columns to the suggestions of policy %s: %d rules change, %d rules removed, %d unchanged.",
		len(cols), u.policy.Name, len(changed), len(removed), same)
	if len(changed) > 0 {
		text += "\n\nChange: " + nameList(changed, 8) + "."
	}
	if len(removed) > 0 {
		text += "\n\nRemoved: " + nameList(removed, 8) + "."
	}
	if len(unmasked) > 0 {
		text += fmt.Sprintf("\n\n⚠ %d of the removed look sensitive, but no method fits them: they will be copied unmasked (%s).",
			len(unmasked), nameList(unmasked, 5))
	}
	text += "\n\nYour own choices in these columns are overwritten. Detect results are not changed. To undo: close without saving, or reload the profile."
	u.maskBulkConfirm("Reset to suggestions", text, "Reset", func() {
		for _, id := range changed {
			u.prof.ColumnRules[id] = plan.set[id]
			u.log(fmt.Sprintf("Masking rule reset: %s → %s", id, plan.set[id].Method))
		}
		for _, id := range removed {
			delete(u.prof.ColumnRules, id)
			u.log("Masking rule removed (reset): " + id)
		}
		u.log(fmt.Sprintf("Reset to suggestions (policy %s): %d shown columns, %d rules changed, %d removed, %d unchanged",
			u.policy.Name, len(cols), len(changed), len(removed), same))
		u.afterMaskBulk()
	})
}

// planNoMasking: the columns with a rule, and which of them look sensitive or
// are key columns (for the warning).
func planNoMasking(cols []*ColInfo, rules map[string]ColumnRule) (withRule, sensitive, keys []string) {
	for _, ci := range cols {
		if _, ok := rules[ci.ID()]; !ok {
			continue
		}
		withRule = append(withRule, ci.ID())
		if ci.Category != "" {
			sensitive = append(sensitive, ci.ID())
		}
		if ci.Key {
			keys = append(keys, ci.ID())
		}
	}
	return
}

// onNoMaskingShown removes the rule of every shown column, after a warning that
// names the sensitive-looking and key columns.
func (u *appUI) onNoMaskingShown() {
	if u.cols == nil {
		return
	}
	withRule, sensitive, keys := planNoMasking(u.shownMaskColumns(), u.prof.ColumnRules)
	if len(withRule) == 0 {
		dialog.ShowInformation("No masking", "None of the shown columns has a masking rule. Nothing to remove.", u.w)
		return
	}
	var text string
	title := "No masking"
	if len(sensitive) > 0 {
		title = "⚠ No masking"
		text = fmt.Sprintf("No masking for %d shown columns. %d of them look sensitive (%s): their data will be copied UNMASKED into the target.",
			len(withRule), len(sensitive), nameList(sensitive, 5))
	} else {
		text = fmt.Sprintf("Remove the masking rule of %d shown columns (%s)? None of them looks sensitive.",
			len(withRule), nameList(withRule, 5))
	}
	if len(keys) > 0 {
		text += fmt.Sprintf("\n\n%d are key columns (%s): their whole key group is no longer masked.", len(keys), nameList(keys, 5))
	}
	text += "\n\nThe audit report and the release check show them as copied unmasked. To undo: close without saving, or reload the profile."
	u.maskBulkConfirm(title, text, "Remove masking", func() {
		for _, id := range withRule {
			delete(u.prof.ColumnRules, id)
			u.log("Masking rule removed: " + id)
		}
		u.log(fmt.Sprintf("No masking for shown columns: %d rules removed (%d sensitive-looking, %d key columns)",
			len(withRule), len(sensitive), len(keys)))
		u.afterMaskBulk()
	})
}

// ---------------------------------------------------------------- one method for many columns

// maskSetMethod is what Set method for shown columns would do.
type maskSetMethod struct {
	set         map[string]ColumnRule // new rule per column
	changed     []string
	skipped     []string // "table.column: why"
	overwritten int      // columns that had another rule
	same        int      // columns that have this rule already
	kept        int      // columns with a rule, left alone (only columns without a rule)
}

// methodMisfit: why a method does not fit a column ("" = it fits).
func methodMisfit(m *MethodInfo, ci *ColInfo) string {
	for _, x := range MethodsFor(ci.Family, ci.Key, ci.NotNull) {
		if x.Name == m.Name {
			return ""
		}
	}
	switch {
	case ci.Key && !m.KeySafe:
		return "key column"
	case ci.NotNull && m.NoNull:
		return "NOT NULL"
	default:
		return "type " + ci.Type
	}
}

// bulkMethods: the methods for Set method for shown columns, with the number
// of columns each fits. The key methods (key_map, key_hash) are left out: they
// change whole key groups and stay a choice per column.
func bulkMethods(cols []*ColInfo) (methods []*MethodInfo, fits map[string]int) {
	fits = map[string]int{}
	for i := range maskMethods {
		m := &maskMethods[i]
		if isKeyMethod(m.Name) {
			continue
		}
		for _, ci := range cols {
			if methodMisfit(m, ci) == "" {
				fits[m.Name]++
			}
		}
		if fits[m.Name] > 0 {
			methods = append(methods, m)
		}
	}
	return methods, fits
}

// planSetMethod: every column the method fits gets it (with the policy's
// options when it is the method of the column's category); the others are
// skipped with the reason.
func planSetMethod(pol *MaskPolicy, cols []*ColInfo, rules map[string]ColumnRule, method string, counter bool) maskSetMethod {
	return planSetMethodWith(pol, cols, rules, method, counter, "", false)
}

// planSetMethodWith also gives the rules the DBA's reason (required for Keep) and,
// with onlyNew, leaves columns that have a rule already alone (e.g. Not sensitive
// for every column still without a decision, in strict privacy mode).
func planSetMethodWith(pol *MaskPolicy, cols []*ColInfo, rules map[string]ColumnRule, method string, counter bool,
	reason string, onlyNew bool) maskSetMethod {
	r := maskSetMethod{set: map[string]ColumnRule{}}
	reason = strings.TrimSpace(reason)
	m := methodByName(method)
	if m == nil {
		return r
	}
	for _, ci := range cols {
		id := ci.ID()
		if _, has := rules[id]; has && onlyNew {
			r.kept++
			continue
		}
		if why := methodMisfit(m, ci); why != "" {
			r.skipped = append(r.skipped, id+": "+why)
			continue
		}
		rule := ColumnRule{Method: method, Reason: reason}
		if pol != nil {
			if cr, ok := pol.Categories[ci.Category]; ok && cr.Method == method {
				rule.Options = cr.Options
			}
		}
		if counter && counterAllowed(method, ci.Family) {
			rule.Options = withCounter(rule.Options, true)
		}
		if cur, has := rules[id]; has {
			if reflect.DeepEqual(cur, rule) {
				r.same++
				continue
			}
			r.overwritten++
		}
		r.set[id] = rule
		r.changed = append(r.changed, id)
	}
	return r
}

// onSetMethodShown: one method for the shown columns (e.g. Not sensitive for a
// lock column that is in every table), after a confirmation.
func (u *appUI) onSetMethodShown() {
	if u.cols == nil || u.prof == nil {
		return
	}
	cols := u.shownMaskColumns()
	if len(cols) == 0 {
		dialog.ShowInformation("Set method", "No columns in the list (outside tables without rows).\nChange the filter first.", u.w)
		return
	}
	methods, fits := bulkMethods(cols)
	labels := make([]string, len(methods))
	byLabel := map[string]string{}
	for i, m := range methods {
		labels[i] = fmt.Sprintf("%s  (fits %d of %d)", m.Label, fits[m.Name], len(cols))
		byLabel[labels[i]] = m.Name
	}
	radio := widget.NewRadioGroup(labels, nil)
	counter := widget.NewCheck("Add a counter (every value unique)", nil)
	counter.Disable()
	radio.OnChanged = func(l string) {
		if counterAllowed(byLabel[l], "") {
			counter.Enable()
		} else {
			counter.SetChecked(false)
			counter.Disable()
		}
	}
	onlyNew := widget.NewCheck("Only columns without a rule (leave existing rules as they are)", nil)
	reason := widget.NewEntry()
	reason.SetPlaceHolder("why this method (goes into the audit report)")
	scroll := container.NewVScroll(radio)
	scroll.SetMinSize(fyne.NewSize(460, 340))
	head := widget.NewLabel(fmt.Sprintf("One method for the %d shown columns (filter: %q). Columns it does not fit are skipped. "+
		"The key methods (one-to-one map, long hash) are set per column: they change a whole key group.",
		len(cols), u.mask.filter.Text))
	head.Wrapping = fyne.TextWrapWord
	// the confirmation opens after this window has closed: closing a window in
	// Fyne also closes every window opened on top of it (Robert's test, 2026-12-18)
	next := func() {}
	d := formDialog(u.w, "Set method for shown columns", "Next...",
		container.NewBorder(head, container.NewVBox(counter, onlyNew, widget.NewLabel("Reason (required for Keep):"), reason), nil, nil, scroll),
		func(say func(string)) bool {
			if radio.Selected == "" {
				say("Choose a method.")
				return false
			}
			if byLabel[radio.Selected] == "keep" && strings.TrimSpace(reason.Text) == "" {
				say("Keep copies the columns unmasked: type the reason (it goes into the audit report).")
				u.w.Canvas().Focus(reason)
				return false
			}
			method, cnt, why, only := byLabel[radio.Selected], counter.Checked, reason.Text, onlyNew.Checked
			next = func() { u.confirmSetMethod(cols, method, cnt, why, only) }
			return true
		})
	d.SetOnClosed(func() {
		n := next
		next = func() {}
		n()
	})
	d.Resize(fyne.NewSize(620, 620))
	d.Show()
}

func (u *appUI) confirmSetMethod(cols []*ColInfo, method string, counter bool, reason string, onlyNew bool) {
	m := methodByName(method)
	plan := planSetMethodWith(u.policy, cols, u.prof.ColumnRules, method, counter, reason, onlyNew)
	label := m.Label
	if counter {
		label += " + counter"
	}
	if len(plan.changed) == 0 {
		msg := fmt.Sprintf("Nothing to change: %d of the shown columns have %s already", plan.same, label)
		if len(plan.skipped) > 0 {
			msg += fmt.Sprintf(", %d are skipped (%s)", len(plan.skipped), nameList(plan.skipped, 5))
		}
		dialog.ShowInformation("Set method", msg+".", u.w)
		return
	}
	text := fmt.Sprintf("%d columns get %s", len(plan.changed), label)
	if plan.overwritten > 0 {
		text += fmt.Sprintf(" (%d existing rules overwritten)", plan.overwritten)
	}
	if plan.same > 0 {
		text += fmt.Sprintf(", %d have it already", plan.same)
	}
	if plan.kept > 0 {
		text += fmt.Sprintf(", %d with a rule left alone", plan.kept)
	}
	text += ".\n\nChange: " + nameList(plan.changed, 8) + "."
	if len(plan.skipped) > 0 {
		text += fmt.Sprintf("\n\nSkipped (method does not fit): %s.", nameList(plan.skipped, 8))
	}
	if method == "keep" || method == "not_sensitive" {
		text += "\n\n⚠ These columns are copied unmasked."
	}
	text += "\n\nTo undo: close without saving, or reload the profile."
	u.maskBulkConfirm("Set method for shown columns", text, "Set "+label, func() {
		for _, id := range plan.changed {
			u.prof.ColumnRules[id] = plan.set[id]
			u.log(fmt.Sprintf("Masking rule: %s → %s", id, label))
		}
		u.log(fmt.Sprintf("Set method for shown columns: %d columns → %s, %d skipped, %d overwritten",
			len(plan.changed), label, len(plan.skipped), plan.overwritten))
		u.afterMaskBulk()
	})
}
