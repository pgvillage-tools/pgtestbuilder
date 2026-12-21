package main

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
)

// Masking tab: detection, rules per column, warnings. The rules are stored in
// the profile and applied during the Build (mask.go).

// Detected has a fixed width; Status (last) takes the rest, so warnings stay readable.
var maskColWidths = []float32{250, 120, 300, 250} // Method: room for "Fake company name + counter"

const methodNone = "– none –"

type maskingView struct {
	u             *appUI
	filter        *widget.Entry
	onlySensitive *widget.Check
	locale        *widget.Select
	policyLb      *widget.Label
	summary       *widget.Label
	list          *widget.List
	view          []*ColInfo
	detectBtn     *widget.Button
	applyBtn      *widget.Button
	reloadBtn     *widget.Button
	newLocaleBtn  *widget.Button
	previewBtn    *widget.Button
	setBtn        *widget.Button // 1.4.2: one method for the shown columns
	resetBtn      *widget.Button // 1.4.2: shown columns back to the suggestions
	noneBtn       *widget.Button // 1.4.2: no masking for the shown columns
	root          fyne.CanvasObject
}

func (u *appUI) policyDir() string { return filepath.Join(filepath.Dir(u.profDir), "policies") }
func (u *appUI) auditDir() string  { return filepath.Join(filepath.Dir(u.profDir), "audit") }

// registryDir holds targets.json (the registered test targets), next to profiles/.
func (u *appUI) registryDir() string { return filepath.Dir(u.profDir) }

func newMaskingView(u *appUI) *maskingView {
	mv := &maskingView{u: u}
	bold := fyne.TextStyle{Bold: true}
	head := func(s string) fyne.CanvasObject { return widget.NewLabelWithStyle(s, fyne.TextAlignLeading, bold) }

	mv.policyLb = widget.NewLabel("Policy: -")
	mv.policyLb.Truncation = fyne.TextTruncateEllipsis
	mv.reloadBtn = widget.NewButton("Reload policy", func() { u.loadPolicy(true) })
	mv.newLocaleBtn = widget.NewButton("New locale...", u.onNewLocale)
	mv.detectBtn = widget.NewButton("Detect", u.onDetect)
	mv.applyBtn = widget.NewButton("Apply suggestions", u.applyMaskSuggestions)
	mv.previewBtn = widget.NewButton("Preview", u.onMaskPreview)
	// bulk actions on the shown columns (the row is labelled "Shown columns:")
	mv.setBtn = widget.NewButton("Set method...", u.onSetMethodShown)
	mv.resetBtn = widget.NewButton("Reset to suggestions...", u.onResetMaskRules)
	mv.noneBtn = widget.NewButton("No masking...", u.onNoMaskingShown)
	mv.locale = widget.NewSelect((*LocaleSet)(nil).Codes(), nil)
	mv.filter = widget.NewEntry()
	mv.filter.SetPlaceHolder("Filter by table or column")
	mv.onlySensitive = widget.NewCheck("Only sensitive-looking or with a rule", nil)
	mv.onlySensitive.SetChecked(true)
	mv.summary = widget.NewLabel("")
	mv.summary.Truncation = fyne.TextTruncateEllipsis

	header := container.New(&colsLayout{widths: maskColWidths},
		head("Table.column"), head("Type"), head("Detected"), head("Method"), head("Status"))
	mv.list = widget.NewList(
		func() int { return len(mv.view) },
		func() fyne.CanvasObject {
			lbl := func() *widget.Label {
				l := widget.NewLabel("")
				l.Truncation = fyne.TextTruncateEllipsis
				return l
			}
			return container.New(&colsLayout{widths: maskColWidths},
				lbl(), lbl(), lbl(), widget.NewButton(methodNone, nil), lbl())
		},
		mv.updateRow,
	)
	// callbacks after the list exists (SetChecked/SetSelected call them)
	mv.filter.OnChanged = func(string) { mv.rebuild() }
	mv.onlySensitive.OnChanged = func(bool) { mv.rebuild() }
	mv.locale.OnChanged = func(l string) { u.setMaskLocale(l) }

	// three rows: the policy and locale; the filter (full width); the actions,
	// with on the right the bulk actions on the shown columns
	policyRow := container.NewBorder(nil, nil, nil,
		container.NewHBox(widget.NewLabel("Locale:"), mv.locale, mv.reloadBtn, mv.newLocaleBtn), mv.policyLb)
	filterRow := container.NewBorder(nil, nil, nil, mv.onlySensitive, mv.filter)
	actionRow := container.NewHBox(mv.detectBtn, mv.applyBtn, mv.previewBtn, layout.NewSpacer(),
		widget.NewLabel("Shown columns:"), mv.setBtn, mv.resetBtn, mv.noneBtn)
	top := container.NewVBox(policyRow, filterRow, actionRow, mv.summary, header, widget.NewSeparator())
	mv.root = container.NewBorder(top, nil, nil, nil, mv.list)
	mv.setEnabled(false)
	return mv
}

func (mv *maskingView) setEnabled(on bool) {
	for _, b := range []*widget.Button{mv.detectBtn, mv.applyBtn, mv.previewBtn, mv.reloadBtn, mv.newLocaleBtn, mv.setBtn, mv.resetBtn, mv.noneBtn} {
		if on {
			b.Enable()
		} else {
			b.Disable()
		}
	}
}

// ---------------------------------------------------------------- state

// loadPolicy reads the profile's policy and recomputes the name detection.
func (u *appUI) loadPolicy(reload bool) {
	if u.prof == nil || u.cat == nil {
		return
	}
	pol, err := LoadPolicy(u.policyDir(), u.prof.Policy)
	if err != nil {
		u.log("Masking policy: " + err.Error())
		dialog.ShowError(fmt.Errorf("masking policy: %w", err), u.w)
		if u.policy == nil {
			pol = DefaultPolicy()
			_ = pol.compile()
		} else {
			return
		}
	} else if reload {
		u.log("Reloaded masking policy " + pol.Path)
	}
	for _, x := range pol.Extended {
		u.log("Masking policy " + pol.Path + ": added " + x + "; the file itself is unchanged (add it there to keep it when editing)")
	}
	if pol.Created {
		u.log("First run: created the masking policy " + pol.Path + " with the built-in defaults " +
			"(edit it to tune detection; Reload policy reads it again)")
	}
	if pol.Locales != nil {
		for _, n := range pol.Locales.Notes {
			u.log("Locales: " + n)
		}
	}
	u.policy = pol
	if l := u.maskLocale(); !pol.Locales.Known(l) {
		u.log("Masking warning: locale " + l + " (profile or policy) is not available; add locales/" + l +
			".json or choose another locale: columns that need it are copied unmasked")
	}
	u.recomputeColumns()
	u.checkPolicyChange()
}

// recomputeColumns redoes name detection and key columns; earlier content
// detection results are kept.
func (u *appUI) recomputeColumns() {
	if u.policy == nil || u.cat == nil || u.prof == nil {
		return
	}
	cols := DetectColumns(u.cat, u.policy, u.prof.VirtualFKs)
	// stored results of an earlier Detect (profile)
	for id, d := range u.prof.Detected {
		if nc := cols[id]; nc != nil {
			nc.Sampled = true
			nc.Category, nc.Reasons = d.Category, append([]string(nil), d.Reasons...)
			nc.JSONPaths = d.JSONPaths
		}
	}
	for id, old := range u.cols {
		if nc := cols[id]; nc != nil && old.Sampled {
			nc.Sampled = true
			for _, r := range old.Reasons {
				if strings.Contains(r, "sampled") {
					nc.Category, nc.Reasons, nc.JSONPaths = old.Category, old.Reasons, old.JSONPaths
				}
			}
		}
	}
	u.cols = cols
	u.mask.rebuild()
}

func (u *appUI) maskLocale() string {
	if u.prof != nil && u.prof.Locale != "" {
		return u.prof.Locale
	}
	if u.policy != nil {
		return u.policy.Locale
	}
	return "NL"
}

func (u *appUI) setMaskLocale(l string) {
	if u.prof == nil || l == "" || l == u.maskLocale() {
		return
	}
	if u.policy != nil && l == u.policy.Locale {
		u.prof.Locale = ""
	} else {
		u.prof.Locale = l
	}
	u.maskEditing = true
	u.markDirty()
	u.maskEditing = false
	u.log("Masking locale for this database: " + l)
}

// tableGetsNoRows: the table gets no rows (Ignore, or Structure only), so its
// columns are not masked, sampled or listed for a rule.
func (u *appUI) tableGetsNoRows(t string) bool { return !tableCopiesRows(u.choices, t) }

// maskPlan gives the masking decisions as the Build will make them (incl. key
// groups); it is cached until the next change.
func (u *appUI) maskPlan() *Masker {
	if u.maskPlanCache == nil {
		u.maskPlanCache, _ = u.newMasker()
	}
	return u.maskPlanCache
}

// maskStatus describes a column's masking state; warn = sensitive-looking and
// copied unmasked.
func (u *appUI) maskStatus(ci *ColInfo) (string, bool) {
	if u.tableGetsNoRows(ci.Table) {
		if u.classOf(ci.Table) == ClassStructure {
			return "Structure only: no rows copied", false
		}
		return "table ignored: not copied", false
	}
	if p := u.maskPlan(); p != nil {
		if mc := p.Lookup(ci.ID()); mc != nil {
			label := mc.Method
			if m := methodByName(mc.Method); m != nil {
				label = m.Label
			}
			switch mc.Status {
			case MaskMasked:
				if mc.Method == "json" {
					if allow, ok := jsonAllowList(mc.Options); ok {
						if len(allow) == 0 {
							label += " (allowlist: every value replaced)"
						} else {
							label += fmt.Sprintf(" (allowlist: %d kept)", len(allow))
						}
					} else if n := len(jsonPaths(mc.Options)); n > 0 {
						label += fmt.Sprintf(" (%d paths)", n)
					} else {
						label += " (all strings)"
					}
				}
				st := "masked: " + label
				if mc.Partial {
					st = "partially masked: " + label
				}
				if mc.Via != "" {
					st = "masked via " + mc.Via + " (" + label + ")"
				}
				if mc.Note != "" {
					// the partial note repeats "partially masked" (1.5.0)
					st += "; " + strings.TrimPrefix(mc.Note, "partially masked: ")
					if !infoNote(mc.Note) {
						st = "⚠ " + st
					}
				}
				return st, false
			case MaskKept:
				if mc.Note != "" {
					return "kept by DBA: " + mc.Note, false
				}
				return "⚠ kept without a reason (the release check asks for one)", true
			case MaskNotSensitive:
				return "not sensitive (DBA)", false
			case MaskNotApplied:
				return "⚠ " + mc.Note, true
			case MaskNoRule:
				if ci.Key {
					return "⚠ key column, no key-safe rule", true
				}
				return "⚠ sensitive-looking, no rule", true
			}
		}
	}
	if ci.Key {
		return "key column (" + ci.KeyReason + ")", false
	}
	return "", false
}

// MaskCounts summarizes the masking state of the copied tables.
type MaskCounts struct {
	Columns, Sensitive, WithRule, Warnings, Keys int
	NotSensitive                                 int // 1.5.1: rules "Not sensitive" (a decision, not in WithRule)
	WarnIDs                                      []string
}

func (u *appUI) maskCounts() MaskCounts {
	var c MaskCounts
	if u.cols == nil || u.prof == nil {
		return c
	}
	for _, ci := range u.cols {
		if u.tableGetsNoRows(ci.Table) {
			continue
		}
		c.Columns++
		if ci.Key {
			c.Keys++
		}
		if ci.Category != "" {
			c.Sensitive++
		}
		if r, ok := u.prof.ColumnRules[ci.ID()]; ok {
			if r.Method == "not_sensitive" {
				c.NotSensitive++
			} else {
				c.WithRule++
			}
		}
		if _, warn := u.maskStatus(ci); warn {
			c.Warnings++
			c.WarnIDs = append(c.WarnIDs, ci.ID())
		}
	}
	sort.Strings(c.WarnIDs)
	return c
}

// ---------------------------------------------------------------- list

// updatePolicyLine shows the policy, and whether it changed since the rules were
// saved (1.5.1: also refreshed by updateSummary, so Save clears the remark).
func (mv *maskingView) updatePolicyLine() {
	u := mv.u
	if u.policy == nil || mv.policyLb == nil {
		return
	}
	t := "Policy: " + u.policy.Path + " (fingerprint " + policyFingerprint(u.policy) + ")"
	if u.prof != nil && u.prof.PolicyFingerprint != policyFingerprint(u.policy) {
		t += " - " + u.policyStatus()
	}
	mv.policyLb.SetText(t)
}

func (mv *maskingView) rebuild() {
	u := mv.u
	if mv.list == nil {
		return
	}
	mv.view = mv.view[:0]
	u.maskPlanCache = nil
	if u.cols == nil || u.prof == nil {
		mv.list.Refresh()
		return
	}
	mv.setEnabled(true)
	mv.updatePolicyLine()
	opts := (*LocaleSet)(nil).Codes()
	if u.policy != nil {
		opts = u.policy.Locales.Codes()
	}
	if cur := u.maskLocale(); !contains(opts, cur) {
		opts = append(opts, cur) // not available: still shown, with a warning in the Log
	}
	if strings.Join(mv.locale.Options, ",") != strings.Join(opts, ",") {
		mv.locale.Options = opts
		mv.locale.Refresh()
	}
	if mv.locale.Selected != u.maskLocale() {
		mv.locale.OnChanged = nil
		mv.locale.SetSelected(u.maskLocale())
		mv.locale.OnChanged = func(l string) { u.setMaskLocale(l) }
	}

	f := strings.ToLower(strings.TrimSpace(mv.filter.Text))
	for _, ci := range u.cols {
		if f != "" && !strings.Contains(strings.ToLower(ci.ID()), f) {
			continue
		}
		_, hasRule := u.prof.ColumnRules[ci.ID()]
		follows := false
		if p := u.maskPlan(); p != nil {
			if mc := p.Lookup(ci.ID()); mc != nil && mc.Via != "" {
				follows = true
			}
		}
		if mv.onlySensitive.Checked && ci.Category == "" && !hasRule && !follows {
			continue
		}
		mv.view = append(mv.view, ci)
	}
	sort.Slice(mv.view, func(i, j int) bool { return mv.view[i].ID() < mv.view[j].ID() })
	mv.list.Refresh()
	mv.updateSummary()
}

func (mv *maskingView) updateSummary() {
	mv.updatePolicyLine()
	c := mv.u.maskCounts()
	rules := fmt.Sprintf("%d with a rule", c.WithRule)
	if c.NotSensitive > 0 {
		rules += fmt.Sprintf(" · %d marked not sensitive", c.NotSensitive)
	}
	text := fmt.Sprintf("%d columns · %d sensitive-looking · %s · %d ⚠ copied unmasked (no usable rule) · %d key columns",
		c.Columns, c.Sensitive, rules, c.Warnings, c.Keys)
	if mv.u.cat != nil && mv.u.prof != nil {
		// the release check of the Build, so problems show before Build is clicked
		rc := mv.u.releaseCheck()
		mode := ""
		if rc.Strict {
			mode = " (strict)"
		}
		if rc.OK() {
			text += " · release check" + mode + ": passed"
		} else {
			text += fmt.Sprintf(" · ⚠ release check%s: %d problem(s)", mode, len(rc.Problems))
		}
	}
	mv.summary.SetText(text)
}

func (mv *maskingView) updateRow(id widget.ListItemID, o fyne.CanvasObject) {
	u := mv.u
	if id >= len(mv.view) {
		return
	}
	ci := mv.view[id]
	objs := o.(*fyne.Container).Objects
	objs[0].(*widget.Label).SetText(ci.ID())
	objs[1].(*widget.Label).SetText(ci.Type)
	det := ""
	if ci.Category != "" {
		det = ci.Category + ": " + strings.Join(ci.Reasons, "; ")
	}
	objs[2].(*widget.Label).SetText(det)

	// A button opens a list of the methods that fit this column. (A dropdown with
	// ~25 methods is taller than the space below a row; Fyne then shifts the menu
	// under the pointer, which made choosing a method impossible.)
	btn := objs[3].(*widget.Button)
	cur := methodNone
	if r, ok := u.prof.ColumnRules[ci.ID()]; ok {
		if m := methodByName(r.Method); m != nil {
			cur = buttonLabel(m.Label)
			if optBool(r.Options, "counter") {
				cur += " + counter"
			}
		}
	}
	if btn.Text != cur {
		btn.SetText(cur)
	}
	if u.tableGetsNoRows(ci.Table) {
		btn.Disable()
	} else {
		btn.Enable()
	}
	colID := ci.ID()
	btn.OnTapped = func() { u.chooseMaskMethod(colID) }

	status, _ := u.maskStatus(ci)
	objs[4].(*widget.Label).SetText(status)
}

// infoNote: a note of a masked column that only informs (how a UNIQUE column
// stays unique, the counter): no ⚠ in the Status column.
func infoNote(note string) bool {
	for _, part := range strings.Split(note, "; ") {
		switch part {
		case "counter: every value unique", "column is UNIQUE: equal values get a number", "one-to-one: column is UNIQUE":
		default:
			return false
		}
	}
	return true
}

// buttonLabel is a method's name as it fits on the Method button: a long label
// without its explanation in brackets ("Fake national ID (BSN / ...)" → "Fake
// national ID"); the method list and the Status column show the whole label.
func buttonLabel(label string) string {
	if len(label) > 22 {
		if i := strings.Index(label, " ("); i > 0 {
			return label[:i]
		}
	}
	return label
}

func (u *appUI) setMaskRule(colID, label string, counter bool, reason string) {
	reason = strings.TrimSpace(reason)
	if label == methodNone {
		if _, ok := u.prof.ColumnRules[colID]; !ok {
			return
		}
		delete(u.prof.ColumnRules, colID)
		u.log("Masking rule removed: " + colID)
	} else {
		m := methodByLabel(label)
		if m == nil {
			return
		}
		counter = counter && counterAllowed(m.Name, "")
		r := u.prof.ColumnRules[colID]
		if r.Method == m.Name && optBool(r.Options, "counter") == counter && r.Reason == reason {
			return
		}
		r = ColumnRule{Method: m.Name, Reason: reason}
		if ci := u.cols[colID]; ci != nil && u.policy != nil {
			if cr, ok := u.policy.Categories[ci.Category]; ok && cr.Method == m.Name {
				r.Options = cr.Options // the policy's default options for this category
			}
		}
		if counter {
			r.Options = withCounter(r.Options, true)
		}
		u.prof.ColumnRules[colID] = r
		what := m.Label
		if counter {
			what += " + counter"
		}
		if reason != "" {
			what += " (" + reason + ")"
		}
		u.log(fmt.Sprintf("Masking rule: %s → %s", colID, what))
	}
	// A rule on a key column changes its whole key group, so all rows are
	// refreshed (the list itself stays: no jump to the top).
	u.maskEditing = true
	u.markDirty()
	u.maskEditing = false
	u.mask.list.Refresh()
	u.mask.updateSummary()
}

// suggestedMethod is the method the policy suggests for a sensitive-looking
// column: the category's method, a key-safe method on key columns, and a
// one-to-one map on UNIQUE columns whose method can produce duplicates.
// ok is false when no method fits the column.
func (u *appUI) suggestedMethod(ci *ColInfo) (method string, cr CategoryRule, ok bool) {
	return suggestMethod(u.cat, u.policy, ci)
}

// applyMaskSuggestions gives every sensitive-looking column without a rule the
// policy's method for its category; key columns get a key-safe method, and so do
// UNIQUE columns whose policy method can produce duplicates.
func (u *appUI) applyMaskSuggestions() {
	if u.cols == nil || u.policy == nil {
		return
	}
	set, skipped, fallback := 0, 0, 0
	for _, ci := range u.cols {
		if ci.Category == "" || u.tableGetsNoRows(ci.Table) {
			continue
		}
		if _, ok := u.prof.ColumnRules[ci.ID()]; ok {
			continue
		}
		r, ok := suggestRule(u.cat, u.policy, ci)
		if !ok {
			skipped++
			continue
		}
		u.prof.ColumnRules[ci.ID()] = r
		if r.Reason != "" {
			u.log(fmt.Sprintf("Masking rule: %s → %s, %s", ci.ID(), r.Method, r.Reason))
			fallback++
		}
		set++
	}
	msg := fmt.Sprintf("Masking suggestions applied (policy "+u.policy.Name+"): %d rules set, %d sensitive-looking columns left without a rule (method does not fit the column)", set, skipped)
	if fallback > 0 {
		msg += fmt.Sprintf("; %d of the rules are the policy's fallback method %s", fallback, u.policy.FallbackMethod)
	}
	u.log(msg)
	if set > 0 {
		u.markDirty()
	}
	u.mask.rebuild()
}

// ---------------------------------------------------------------- content detection

func (u *appUI) onDetect() {
	if u.cat == nil || u.policy == nil {
		return
	}
	src, cat, limit, pol := u.src, u.cat, u.policy.SampleRows, u.policy
	ignored := map[string]bool{}
	for _, n := range cat.Names {
		if u.tableGetsNoRows(n) {
			ignored[n] = true
		}
	}
	u.mask.detectBtn.Disable()
	dlogBeginRun("detect")
	u.log(fmt.Sprintf("Content detection: sampling up to %s rows per table (read-only) ...", fmtCount(int64(limit))))
	start := time.Now()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		samples, rep, err := SampleColumns(ctx, src, cat, limit, pol.textChars(), func(t string) bool { return ignored[t] }, func(s string) {
			fyne.Do(func() { u.status.SetText(s) })
		})
		outcome := "done"
		if err != nil {
			outcome = "failed"
			dlog("error", "", -1, -1, "Detect failed: "+err.Error())
		}
		total := time.Since(start)
		fyne.Do(func() {
			defer dlogEndRun(outcome, total, nil)
			u.mask.detectBtn.Enable()
			u.status.SetText("Ready")
			if err != nil {
				u.log("Content detection failed: " + err.Error())
				dialog.ShowError(err, u.w)
				return
			}
			before := 0
			for _, ci := range u.cols {
				if ci.Category != "" {
					before++
				}
			}
			// start from name detection only, so earlier content results are replaced;
			// tables that were not sampled now (ignored, empty, failed) keep theirs
			notSampled := rep.NotSampled()
			kept := map[string]DetectedInfo{}
			for id, d := range u.prof.Detected {
				if notSampled[tableOfColumn(id)] {
					kept[id] = d
				}
			}
			fresh := DetectColumns(u.cat, pol, u.prof.VirtualFKs)
			ApplySamples(fresh, samples, pol)
			for id, d := range kept {
				if nc := fresh[id]; nc != nil {
					nc.Sampled = true
					nc.Category, nc.Reasons, nc.JSONPaths = d.Category, append([]string(nil), d.Reasons...), d.JSONPaths
				}
			}
			oldCols := u.cols
			u.cols = fresh
			u.storeDetection(samples, kept)
			after := 0
			for _, ci := range u.cols {
				if ci.Category != "" {
					after++
				}
			}
			skipped := ""
			if len(rep.Failed) > 0 {
				skipped = fmt.Sprintf(", %d skipped (error)", len(rep.Failed))
			}
			u.log(fmt.Sprintf("Content detection: %d tables (%d columns) sampled%s in %s; %d sensitive-looking columns (was %d)",
				rep.Sampled, len(samples), skipped, time.Since(start).Round(time.Millisecond), after, before))
			if n := len(rep.Ignored) + len(rep.Empty); n > 0 {
				u.log(fmt.Sprintf("Content detection: not sampled: %d tables without rows (Ignore, Structure only) and %d tables with 0 rows "+
					"(statistics); earlier results for them are kept", len(rep.Ignored), len(rep.Empty)))
			}
			if len(rep.Failed) > 0 {
				var names []string
				for t := range rep.Failed {
					names = append(names, t)
				}
				sort.Strings(names)
				for _, t := range names {
					u.log("Content detection warning: " + t + " skipped (" + rep.Failed[t] + "); its columns are only checked by name")
				}
				dialog.ShowInformation("Content detection", fmt.Sprintf("%d table(s) could not be sampled and were skipped "+
					"(see the Log), e.g. %s:\n%s\n\nTheir columns are only checked by name; the other tables were sampled.",
					len(names), names[0], rep.Failed[names[0]]), u.w)
			}
			u.mask.rebuild()
			u.checkDetectChanges(oldCols)
		})
	}()
}

// newMasker prepares the masking of a Build (a new random Build key each time).
func (u *appUI) newMasker() (*Masker, error) {
	if u.cat == nil || u.prof == nil {
		return nil, fmt.Errorf("no source schema loaded")
	}
	return NewMasker(u.cat, u.cols, u.prof, u.policy, func(t string) bool { return !u.tableGetsNoRows(t) }, "pg_temp")
}

// storeDetection keeps the content detection results in the profile: every
// column whose category comes from its sampled content (no values are stored).
func (u *appUI) storeDetection(samples map[string][]string, kept map[string]DetectedInfo) {
	now := time.Now()
	u.prof.DetectedAt = &now
	u.prof.Detected = map[string]DetectedInfo{}
	u.prof.DetectedColumns = detectedColumns(u.cat)
	for id, d := range kept {
		u.prof.Detected[id] = d // tables not sampled this time
	}
	for id := range samples {
		ci := u.cols[id]
		if ci == nil || ci.Category == "" {
			continue
		}
		fromContent := false
		for _, r := range ci.Reasons {
			if strings.Contains(r, "sampled") {
				fromContent = true
			}
		}
		if fromContent {
			u.prof.Detected[id] = DetectedInfo{Category: ci.Category, Reasons: append([]string(nil), ci.Reasons...), JSONPaths: ci.JSONPaths}
		}
	}
	// 1.5.1: the paths seen in the sampled JSON documents (columns not sampled
	// this time keep what an earlier Detect saw)
	seen := map[string][]string{}
	for id, p := range u.prof.JSONSeen {
		if _, again := samples[id]; !again && u.cols[id] != nil {
			seen[id] = p
		}
	}
	for id, vals := range samples {
		if ci := u.cols[id]; ci != nil && ci.Family == "json" {
			seen[id] = jsonSeenPaths(vals)
		}
	}
	u.prof.JSONSeen = seen
	u.maskEditing = true
	u.markDirty()
	u.maskEditing = false
	u.log(fmt.Sprintf("Content detection results stored in the profile (%d columns); click Save to keep them", len(u.prof.Detected)))
}

// onMaskPreview shows original and masked values of the masked columns in the
// list (use the filter to pick a table), with a preview key of its own.
func (u *appUI) onMaskPreview() {
	m, err := u.newMasker()
	if err != nil {
		dialog.ShowError(err, u.w)
		return
	}
	var ids []string
	for _, ci := range u.mask.view {
		if mc := m.Lookup(ci.ID()); mc != nil && mc.Status == MaskMasked {
			ids = append(ids, ci.ID())
		}
	}
	if len(ids) == 0 {
		dialog.ShowInformation("Masking preview", "No masked columns in the list.\nSet a method on a column first (or clear the filter).", u.w)
		return
	}
	src := u.src
	u.mask.previewBtn.Disable()
	u.status.SetText("Masking preview...")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		res, err := MaskPreview(ctx, src, m, ids, 5)
		fyne.Do(func() {
			u.mask.previewBtn.Enable()
			u.status.SetText("Ready")
			if err != nil {
				u.log("Masking preview failed: " + err.Error())
				dialog.ShowError(err, u.w)
				return
			}
			u.showMaskPreview(res)
		})
	}()
}

func (u *appUI) showMaskPreview(res []PreviewColumn) {
	text := maskPreviewText(res, func(c PreviewColumn) string {
		label := c.Method
		if mi := methodByName(c.Method); mi != nil {
			label = mi.Label
		}
		if mc := u.maskPlan().Lookup(c.ID); mc != nil && mc.Via != "" {
			label += ", via " + mc.Via
		}
		return label
	})
	// 1.5.1: a label in a scroll box (not an entry), so it opens at the left edge
	box := widget.NewLabelWithStyle(text, fyne.TextAlignLeading, fyne.TextStyle{Monospace: true})
	d := dialog.NewCustom("Masking preview", "Close", container.NewScroll(box), u.w)
	d.Resize(fyne.NewSize(1100, 700))
	d.Show()
}

// maskPreviewText is the text of the Masking preview. Values are shown on one
// line, cut at 70 characters, original and masked side by side; a JSON column
// (1.5.1) shows both documents in full (up to previewJSONMax characters) on lines
// of previewJSONLine characters, so every kept and replaced value can be checked.
func maskPreviewText(res []PreviewColumn, labelOf func(PreviewColumn) string) string {
	cut := func(s string) string {
		s = strings.ReplaceAll(s, "\n", " ")
		if r := []rune(s); len(r) > 70 {
			return string(r[:69]) + "…"
		}
		return s
	}
	var b strings.Builder
	b.WriteString("Original values from the source, shown on this screen only. Masked with a preview key:\n" +
		"the masked values differ from every Build (each Build has its own key).\n")
	for _, c := range res {
		fmt.Fprintf(&b, "\n%s  (%s)\n", c.ID, labelOf(c))
		if len(c.Pairs) == 0 {
			b.WriteString("    (no rows)\n")
		}
		if c.Method == "json" {
			for i, p := range c.Pairs {
				if i > 0 {
					b.WriteString("\n")
				}
				writeWrapped(&b, "    before: ", p[0])
				writeWrapped(&b, "    after:  ", p[1])
			}
			continue
		}
		w := 0
		for _, p := range c.Pairs {
			w = max(w, len([]rune(cut(p[0]))))
		}
		for _, p := range c.Pairs {
			o := cut(p[0])
			fmt.Fprintf(&b, "    %s%s  →  %s\n", o, strings.Repeat(" ", w-len([]rune(o))), cut(p[1]))
		}
	}
	return b.String()
}

const (
	previewJSONLine = 100
	previewJSONMax  = 2000
)

// writeWrapped writes s after head, on lines of at most previewJSONLine
// characters; the next lines are indented as far as head. 1.5.1: a line ends
// after the last space in it (after ", " in JSON), not in the middle of a word;
// only a word longer than half a line is cut.
func writeWrapped(b *strings.Builder, head, s string) {
	r := []rune(strings.ReplaceAll(s, "\n", " "))
	more := ""
	if len(r) > previewJSONMax {
		r, more = r[:previewJSONMax], fmt.Sprintf(" … (%d more characters)", len([]rune(s))-previewJSONMax)
	}
	pad := strings.Repeat(" ", len([]rune(head)))
	for i, j, first := 0, 0, true; first || i < len(r); i, first = j, false {
		j = min(i+previewJSONLine, len(r))
		if j < len(r) {
			for k := j; k > i+previewJSONLine/2; k-- {
				if r[k-1] == ' ' {
					j = k
					break
				}
			}
		}
		if first {
			b.WriteString(head)
		} else {
			b.WriteString(pad)
		}
		b.WriteString(string(r[i:j]))
		if j == len(r) {
			b.WriteString(more)
		}
		b.WriteString("\n")
	}
}

// detectNote warns when content detection was never run for this source.
func (u *appUI) detectNote() string {
	if u.prof == nil {
		return ""
	}
	if u.prof.DetectedAt == nil {
		return "⚠ Detect has never been run for this source: columns that are only recognisable by\n" +
			"their content (e.g. JSON or free text with emails) may be copied unmasked."
	}
	return "Content detection: last run " + u.prof.DetectedAt.Format("2006-01-02 15:04") + "."
}

// releaseCheck runs the release check on the profile as it is now (release.go).
func (u *appUI) releaseCheck() ReleaseCheck {
	m, err := u.newMasker()
	if err != nil {
		return ReleaseCheck{Problems: []ReleaseProblem{{Kind: RelNotApplied, Text: "masking: " + err.Error()}}}
	}
	return CheckRelease(releaseInput{cat: u.cat, masker: m, prof: u.prof, pol: u.policy,
		copied: func(t string) bool { return !u.tableGetsNoRows(t) }, newProfile: u.profNew})
}

// maskBuildNote is shown in the Build confirmation.
func (u *appUI) maskBuildNote() string {
	m, err := u.newMasker()
	if err != nil {
		return "Masking: " + err.Error()
	}
	c := m.Counts()
	note := fmt.Sprintf("Masking: %d columns masked (%d of them only partially), %d kept, %d not sensitive.",
		c[MaskMasked], m.PartialCount(), c[MaskKept], c[MaskNotSensitive])
	if n := c[MaskNoRule] + c[MaskNotApplied]; n > 0 {
		note += fmt.Sprintf("\n⚠ %d sensitive-looking columns are copied UNMASKED (see the Masking tab and the Log).", n)
	}
	if d := u.detectNote(); d != "" {
		note += "\n" + d
	}
	return note
}

// chooseMaskMethod lets the DBA pick a method for one column.
func (u *appUI) chooseMaskMethod(colID string) {
	ci := u.cols[colID]
	if ci == nil {
		return
	}
	opts := []string{methodNone}
	for _, m := range MethodsFor(ci.Family, ci.Key, ci.NotNull) {
		if m.Name == "json" {
			// 1.5.1: the method for a JSON column first, where it is always visible
			opts = append([]string{methodNone, m.Label}, opts[1:]...)
			continue
		}
		opts = append(opts, m.Label)
	}
	cur := methodNone
	if r, ok := u.prof.ColumnRules[colID]; ok {
		if m := methodByName(r.Method); m != nil {
			cur = m.Label
			if !contains(opts, cur) {
				opts = append(opts, cur) // a rule that no longer fits stays visible
			}
		}
	}
	radio := widget.NewRadioGroup(opts, nil)
	radio.SetSelected(cur)
	// counter (1.4.3): only for the name, company, address and login methods
	counter := widget.NewCheck("Add a counter (every value unique)", nil)
	counter.SetChecked(optBool(u.prof.ColumnRules[colID].Options, "counter"))
	curCounter := counter.Checked
	fitCounter := func(label string) {
		if m := methodByLabel(label); m != nil && counterAllowed(m.Name, ci.Family) {
			counter.Enable()
		} else {
			counter.SetChecked(false)
			counter.Disable()
		}
	}
	fitCounter(cur)
	radio.OnChanged = fitCounter
	info := fmt.Sprintf("%s (%s)", colID, ci.Type)
	if ci.Category != "" {
		info += "\nDetected: " + ci.Category
	}
	if ci.Key {
		info += "\nKey column (" + ci.KeyReason + "): only key-safe methods"
	}
	scroll := container.NewVScroll(radio)
	scroll.SetMinSize(fyne.NewSize(360, 420))
	// the DBA's reason (1.5.0): required for Keep, optional otherwise; in the audit report
	curReason := u.prof.ColumnRules[colID].Reason
	reason := widget.NewEntry()
	reason.SetText(curReason)
	reason.SetPlaceHolder("why this method (goes into the audit report)")
	reasonBox := container.NewVBox(widget.NewLabel("Reason (required for Keep):"), reason)
	keepLabel := methodByName("keep").Label
	// keepOK: Keep copies the column unmasked, so it needs the DBA's reason
	keepOK := func(label string, say func(string)) bool {
		if label == keepLabel && strings.TrimSpace(reason.Text) == "" {
			say("Keep copies the column unmasked: type the reason (it goes into the audit report).")
			u.w.Canvas().Focus(reason)
			return false
		}
		return true
	}
	if ci.Family != "json" {
		d := formDialog(u.w, "Masking method", "Set",
			container.NewBorder(widget.NewLabel(info), container.NewVBox(counter, reasonBox), nil, nil, scroll), func(say func(string)) bool {
				if radio.Selected == "" || (radio.Selected == cur && counter.Checked == curCounter && reason.Text == curReason) {
					return true
				}
				if !keepOK(radio.Selected, say) {
					return false
				}
				u.setMaskRule(colID, radio.Selected, counter.Checked, reason.Text)
				return true
			})
		d.Show()
		return
	}

	// JSON column (1.5.0): three ways for the JSON method.
	jsonLabel := methodByName("json").Label
	const (
		modeAllow = "Allowlist: only these paths kept, every other value replaced"
		modeAuto  = "All strings (partial): keys like email get their method, other strings scrubbed"
		modePaths = "Paths (partial): only the listed paths masked"
	)
	curOpts := u.prof.ColumnRules[colID].Options
	paths := widget.NewMultiLineEntry()
	paths.TextStyle = fyne.TextStyle{Monospace: true}
	mode := widget.NewRadioGroup([]string{modeAllow, modeAuto, modePaths}, nil)
	help := widget.NewLabel("")
	help.Wrapping = fyne.TextWrapWord
	// each mode keeps its own text: a "path = method" line of Paths would mean
	// "keep this path" in the allowlist, the opposite (Robert's test, 2026-12-18)
	texts := map[string]string{}
	lastMode := ""
	mode.OnChanged = func(m string) {
		if lastMode != "" {
			texts[lastMode] = paths.Text
		}
		paths.SetText(texts[m])
		lastMode = m
		switch m {
		case modeAllow:
			paths.SetPlaceHolder("$.id\n$.contact.country")
			help.SetText("One path per line that may stay as it is (everything below it too). Every other string " +
				"becomes filler text, every other number NULL; the structure stays. Empty = every value replaced.")
		case modePaths:
			paths.SetPlaceHolder("$.contact.email = fake_email\n$.contact.phone = fake_phone")
			help.SetText("One per line: path = method. Only the listed paths are masked; the rest stays as it is.")
		default:
			paths.SetPlaceHolder("")
			help.SetText("No paths: keys like email or phone get their method, other strings are scrubbed; " +
				"numbers under other keys stay. Names without a pattern are not found.")
		}
	}
	if allow, ok := jsonAllowList(curOpts); ok {
		texts[modeAllow] = strings.Join(allow, "\n")
		mode.SetSelected(modeAllow)
	} else if len(jsonPaths(curOpts)) > 0 {
		texts[modePaths] = pathsText(curOpts)
		mode.SetSelected(modePaths)
	} else if _, has := u.prof.ColumnRules[colID]; has {
		mode.SetSelected(modeAuto)
	} else {
		mode.SetSelected(modeAllow)
	}
	fill := widget.NewButton("Fill from Detect", func() {
		if mode.Selected == modePaths {
			paths.SetText(u.detectedPathsText(ci))
		} else {
			texts[modePaths] = u.detectedPathsText(ci)
			mode.SetSelected(modePaths)
		}
		radio.SetSelected(jsonLabel)
	})
	if len(ci.JSONPaths) == 0 {
		fill.Disable()
	}
	pathsBox := container.NewBorder(container.NewVBox(widget.NewSeparator(), mode, help), container.NewVBox(container.NewHBox(fill), reasonBox), nil, nil,
		sizedBox(paths, 110)) // the box keeps room for its lines (it was squeezed away, Robert's test 2026-12-21)
	split := container.NewVSplit(scroll, pathsBox)
	split.SetOffset(0.3)
	// the method list scrolls; the JSON part needs the room. 1.5.1: a little more
	// room, and JSON comes right after "none" (see chooseMaskMethod), so it shows
	// in full (it was half cut off, Robert's test 2026-12-21)
	scroll.SetMinSize(fyne.NewSize(360, 200))
	warned := "" // 1.5.1: the path list a "not seen" warning was given for; Set again = keep anyway
	unseenOK := func(list []string, say func(string)) bool {
		miss, checked := jsonUnseen(list, u.prof.JSONSeen[colID])
		if !checked && len(list) > 0 {
			u.log("JSON paths of " + colID + " not checked: no paths stored by Detect (run Detect again)")
		}
		key := mode.Selected + "\n" + strings.Join(list, "\n")
		if len(miss) == 0 || warned == key {
			if len(miss) > 0 {
				u.log(fmt.Sprintf("JSON path(s) of %s set by %s although not in the sampled documents: %s", colID, osUser(), strings.Join(miss, ", ")))
			}
			return true
		}
		warned = key
		say(fmt.Sprintf("Not in the documents Detect sampled: %s. Check the spelling; click Set again to keep it anyway.", strings.Join(miss, ", ")))
		return false
	}
	d := formDialog(u.w, "Masking method", "Set",
		container.NewBorder(widget.NewLabel(info), nil, nil, nil, split), func(say func(string)) bool {
			if radio.Selected == "" {
				return true
			}
			if radio.Selected != jsonLabel {
				if radio.Selected != cur || reason.Text != curReason {
					if !keepOK(radio.Selected, say) {
						return false
					}
					u.setMaskRule(colID, radio.Selected, false, reason.Text)
				}
				return true
			}
			var opts map[string]any
			switch mode.Selected {
			case modeAllow:
				list, err := parseAllowPaths(paths.Text)
				if err != nil {
					say(err.Error())
					return false
				}
				if !unseenOK(list, say) {
					return false
				}
				allow := make([]any, len(list))
				for i, x := range list {
					allow[i] = x
				}
				opts = map[string]any{"allow": allow}
			case modePaths:
				p, err := parsePaths(paths.Text)
				if err != nil {
					say(err.Error())
					return false
				}
				keys := make([]string, 0, len(p))
				for k := range p {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				if !unseenOK(keys, say) {
					return false
				}
				if len(p) > 0 {
					opts = map[string]any{"paths": p}
				}
			}
			u.setJSONRule(colID, opts, reason.Text)
			return true
		})
	d.Resize(fyne.NewSize(680, 900))
	d.Show()
}

// pathsText shows the "paths" option of a json rule, one "path = method" per line.
func pathsText(o map[string]any) string {
	m, _ := o["paths"].(map[string]any)
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%s = %v\n", k, m[k])
	}
	return b.String()
}

// detectedPathsText proposes paths from content detection, with the policy's
// method for the category found there (scrub when it has no JSON method).
func (u *appUI) detectedPathsText(ci *ColInfo) string {
	keys := make([]string, 0, len(ci.JSONPaths))
	for k := range ci.JSONPaths {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		meth := "scrub"
		if u.policy != nil {
			if m := u.policy.Categories[ci.JSONPaths[k]].Method; jsonMethods[m] {
				meth = m
			}
		}
		p := "$." + k
		if k == "." {
			p = "$"
		}
		fmt.Fprintf(&b, "%s = %s\n", p, meth)
	}
	return b.String()
}

// parsePaths reads "path = method" lines (empty = no paths: all strings).
func parsePaths(text string) (map[string]any, error) {
	out := map[string]any{}
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		p, meth, ok := strings.Cut(line, "=")
		p, meth = strings.TrimSpace(p), strings.TrimSpace(meth)
		if !ok || p == "" || meth == "" {
			return nil, fmt.Errorf("line %d: use  path = method,  e.g.  $.contact.email = fake_email", i+1)
		}
		if !strings.HasPrefix(p, "$") {
			p = "$." + strings.TrimPrefix(p, ".")
		}
		if strings.ContainsAny(p, "[]*") {
			return nil, fmt.Errorf("line %d: %s: array indexes are not supported; give the path to the array itself (all strings below it are masked)", i+1, p)
		}
		if !jsonMethods[meth] {
			var ok []string
			for m := range jsonMethods {
				ok = append(ok, m)
			}
			sort.Strings(ok)
			return nil, fmt.Errorf("line %d: %q cannot be used inside JSON; use one of: %s", i+1, meth, strings.Join(ok, ", "))
		}
		out[p] = meth
	}
	return out, nil
}

// parseAllowPaths reads the allowlist: one path per line ("$" = the whole document).
func parseAllowPaths(text string) ([]string, error) {
	var out []string
	for n, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.Contains(line, "=") {
			// "path = method" belongs to Paths: here it would keep the path unmasked
			return nil, fmt.Errorf("line %d (%s): an allowlist line is a path to keep, without \"= method\" "+
				"(that is the Paths mode)", n+1, line)
		}
		out = append(out, normAllowPath(line))
	}
	return out, nil
}

// setJSONRule sets the json method with its options: an allowlist ("allow"),
// paths ("paths"), or none (all strings); reason is the DBA's reason.
func (u *appUI) setJSONRule(colID string, opts map[string]any, reason string) {
	r := ColumnRule{Method: "json", Options: opts, Reason: strings.TrimSpace(reason)}
	u.prof.ColumnRules[colID] = r
	if allow, ok := jsonAllowList(opts); ok {
		u.log(fmt.Sprintf("Masking rule: %s → JSON allowlist (%d path(s) kept)", colID, len(allow)))
	} else if n := len(jsonPaths(opts)); n > 0 {
		u.log(fmt.Sprintf("Masking rule: %s → JSON paths (%d)", colID, n))
	} else {
		u.log("Masking rule: " + colID + " → JSON (all strings)")
	}
	u.maskEditing = true
	u.markDirty()
	u.maskEditing = false
	u.mask.list.Refresh()
	u.mask.updateSummary()
}

// ---------------------------------------------------------------- new locale

// onNewLocale asks for a code and a name and writes locales/<CODE>.json with
// placeholders and default formats (see NewLocaleFile), then reads the
// locales again and offers to open the file.
func (u *appUI) onNewLocale() {
	code, name := widget.NewEntry(), widget.NewEntry()
	code.SetPlaceHolder("e.g. KE (2 or 3 capital letters)")
	name.SetPlaceHolder("e.g. Kenya")
	items := []*widget.FormItem{widget.NewFormItem("Code", code), widget.NewFormItem("Name", name)}
	d := dialog.NewForm("New locale", "Create", "Cancel", items, func(ok bool) {
		if !ok {
			return
		}
		var set *LocaleSet
		if u.policy != nil {
			set = u.policy.Locales
		}
		path, err := NewLocaleFile(localeDir(u.policyDir()), code.Text, name.Text, set)
		if err != nil {
			u.log("New locale: " + err.Error())
			dialog.ShowError(err, u.w)
			return
		}
		c := strings.ToUpper(strings.TrimSpace(code.Text))
		u.log("New locale " + c + " created: " + path + "; replace the placeholders and check the formats, then click Reload policy")
		u.loadPolicy(true)
		msg := widget.NewLabel("Locale " + c + " was created with placeholders (Firstname1, Street1, ...) and default formats:\n\n" +
			path + "\n\nReplace the placeholders with real values of the country and check the formats (phone, postcode, " +
			"national ID, optionally IBAN); every part has a help text. Then click Reload policy.\n\n" +
			c + " is already in the locale list; until the placeholders are replaced it produces values such as Firstname3.")
		msg.Wrapping = fyne.TextWrapWord
		var dd dialog.Dialog
		openBtn := widget.NewButton("Open file", func() { u.openPath(path) })
		openBtn.Importance = widget.HighImportance
		buttons := container.NewHBox(openBtn, widget.NewButton("Open folder", func() { u.openPath(filepath.Dir(path)) }),
			widget.NewButton("Close", func() { dd.Hide() }))
		box := container.NewBorder(nil, container.NewCenter(buttons), nil, nil, msg)
		dd = dialog.NewCustomWithoutButtons("New locale "+c, box, u.w)
		dd.Resize(fyne.NewSize(620, 300))
		dd.Show()
	}, u.w)
	d.Resize(fyne.NewSize(420, 200))
	d.Show()
}

// detectedColumns: every column with its type, as Detect saw the schema.
func detectedColumns(cat *Catalog) map[string]string {
	out := map[string]string{}
	if cat == nil {
		return out
	}
	for _, tn := range cat.Names {
		for _, c := range cat.Tables[tn].Columns {
			out[tn+"."+c.Name] = c.Type
		}
	}
	return out
}
