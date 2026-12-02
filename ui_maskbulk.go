package main

import (
	"fmt"
	"reflect"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

// Bulk actions of the Masking tab (1.4.2). Both act on the columns the list
// shows (the filter plus "Only sensitive-looking or with a rule"), leave out
// ignored tables, and ask for a confirmation first.

// shownMaskColumns: the columns in the list, without those of ignored tables.
func (u *appUI) shownMaskColumns() []*ColInfo {
	if u.mask == nil {
		return nil
	}
	var out []*ColInfo
	for _, ci := range u.mask.view {
		if !u.tableIgnored(ci.Table) {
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
