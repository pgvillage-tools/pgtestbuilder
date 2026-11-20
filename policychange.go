package main

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

// Policy changes: the profile records with which masking policy its rules were
// last saved (fingerprint) and what that policy suggested per sensitive-looking
// column. When the policy is different on the next load, the tool shows what
// changed for this schema and can update the rules that still follow the old
// suggestion; rules the DBA chose differently are left alone.

// currentSuggestions: "category:method" per sensitive-looking column of the
// copied tables, as the current policy suggests it.
func (u *appUI) currentSuggestions() map[string]string {
	if u.cols == nil || u.policy == nil {
		return map[string]string{}
	}
	return policySuggestions(u.cat, u.policy, u.cols)
}

// recordPolicy stores the current policy and its suggestions in the profile
// (on Save: the rules are now reviewed with this policy).
func (u *appUI) recordPolicy() {
	if u.prof == nil || u.policy == nil || u.cols == nil {
		return
	}
	u.prof.PolicyFingerprint = policyFingerprint(u.policy)
	u.prof.PolicySuggestions = u.currentSuggestions()
	u.policyChanges = nil
}

// policyStatus describes the policy against the profile, for the log, the
// Masking tab and the audit report.
func (u *appUI) policyStatus() string {
	if u.prof == nil || u.policy == nil {
		return ""
	}
	now := policyFingerprint(u.policy)
	switch u.prof.PolicyFingerprint {
	case "":
		return "the profile does not record which policy its rules were made with"
	case now:
		return "the rules were saved with this policy"
	}
	return fmt.Sprintf("the policy changed since the rules were saved (%s → %s)", u.prof.PolicyFingerprint, now)
}

// checkPolicyChange compares the current policy with the one in the profile.
func (u *appUI) checkPolicyChange() {
	u.policyChanges = nil
	if u.prof == nil || u.policy == nil || u.cols == nil {
		return
	}
	now := policyFingerprint(u.policy)
	if u.prof.PolicyFingerprint == now {
		return
	}
	if u.profNew && u.prof.PolicyFingerprint == "" && len(u.prof.ColumnRules) == 0 {
		// A new profile has no earlier policy, so nothing changed: the
		// suggestions of the current policy are simply applied.
		u.applyMaskSuggestions()
		u.recordPolicy()
		return
	}
	changes := policyDiff(u.prof.PolicyFingerprint, u.prof.PolicySuggestions, u.currentSuggestions(), u.prof.ColumnRules,
		func(id string) bool { return u.cols[id] != nil }, func(id string) bool { return u.tableIgnored(tableOfColumn(id)) })
	u.policyChanges = changes
	u.log("Masking policy: " + u.policyStatus())
	if len(changes) == 0 {
		if u.prof.PolicyFingerprint != "" {
			u.log("Masking policy: no change in the suggestions for this schema; saving the profile records the new policy")
		}
		return
	}
	for _, c := range changes {
		u.log("Masking policy: " + c.text())
	}
	u.showPolicyChanges()
}

// showPolicyChanges lists the changes and offers to update the rules that
// still follow the old suggestion.
func (u *appUI) showPolicyChanges() {
	var intro string
	if u.prof.PolicyFingerprint == "" {
		intro = "This profile does not record which masking policy its rules were made with.\n" +
			"These rules differ from what the current policy suggests (some may be deliberate):\n\n"
	} else {
		intro = fmt.Sprintf("The masking policy changed since this profile was saved (%s → %s).\nFor this schema:\n\n",
			u.prof.PolicyFingerprint, policyFingerprint(u.policy))
	}
	u.showRuleChanges("Masking policy changed", intro,
		"Saving the profile records the current policy, so this list is not shown again.",
		u.policyChanges, "new policy suggestion", "Masking policy")
}

// checkDetectChanges runs after Detect: it compares what the policy suggested
// per column before (oldCols) and after the new results, and offers to update
// the rules that still follow the old suggestion (e.g. customers.name, found
// to hold company names: fake_full_name → fake_company). Rules the DBA chose
// differently are listed but left alone.
func (u *appUI) checkDetectChanges(oldCols map[string]*ColInfo) {
	if u.prof == nil || u.policy == nil || u.cols == nil || oldCols == nil {
		return
	}
	before := policySuggestions(u.cat, u.policy, oldCols)
	after := u.currentSuggestions()
	changes := policyDiff("detect", before, after, u.prof.ColumnRules,
		func(id string) bool { return u.cols[id] != nil }, func(id string) bool { return u.tableIgnored(tableOfColumn(id)) })
	if len(changes) == 0 {
		u.log("Content detection: no change in the suggested methods")
		return
	}
	for _, c := range changes {
		u.log("Content detection: " + c.text())
	}
	u.showRuleChanges("Detect changed suggestions",
		"Content detection changed what the policy suggests for these columns:\n\n",
		"Rules you chose yourself are never changed. Save the profile to keep the updated rules.",
		changes, "suggestion after Detect", "Content detection")
}

// showRuleChanges lists changed suggestions and offers to update the rules
// that still follow the old suggestion.
func (u *appUI) showRuleChanges(title, intro, footer string, changes []PolicyChange, reason, logPrefix string) {
	var upd, manual []string
	for _, c := range changes {
		if c.updatable() {
			upd = append(upd, "• "+c.text())
		} else {
			manual = append(manual, "• "+c.text())
		}
	}
	var b strings.Builder
	b.WriteString(intro)
	if len(upd) > 0 {
		fmt.Fprintf(&b, "Can be updated to the new suggestion (%d):\n%s\n\n", len(upd), strings.Join(upd, "\n"))
	}
	if len(manual) > 0 {
		fmt.Fprintf(&b, "Rules chosen differently, or no fitting method; check them yourself (%d):\n%s\n\n", len(manual), strings.Join(manual, "\n"))
	}
	b.WriteString(footer)
	text := widget.NewLabel(b.String())
	text.Wrapping = fyne.TextWrapWord
	scroll := container.NewVScroll(text)
	scroll.SetMinSize(fyne.NewSize(760, 380))
	if len(upd) == 0 {
		d := dialog.NewCustom(title, "Close", scroll, u.w)
		d.Show()
		return
	}
	d := dialog.NewCustomConfirm(title, fmt.Sprintf("Update %d rules", len(upd)), "Later", scroll,
		func(ok bool) {
			if ok {
				u.updateRules(changes, reason, logPrefix)
			}
		}, u.w)
	d.Show()
}

// updateRules gives the updatable columns the new suggestion.
func (u *appUI) updateRules(changes []PolicyChange, reason, logPrefix string) {
	n := 0
	for _, c := range changes {
		if !c.updatable() {
			continue
		}
		ci := u.cols[c.Column]
		if ci == nil {
			continue
		}
		r, ok := suggestRule(u.cat, u.policy, ci)
		if !ok {
			continue
		}
		method := r.Method
		// keep a locale set on the column
		if old, had := u.prof.ColumnRules[c.Column]; had {
			r.Locale, r.LocaleFrom = old.Locale, old.LocaleFrom
		}
		u.prof.ColumnRules[c.Column] = r
		u.log(fmt.Sprintf("Masking rule: %s → %s (%s)", c.Column, method, reason))
		n++
	}
	u.log(fmt.Sprintf("%s: %d rules updated to the new suggestions; save the profile to keep them", logPrefix, n))
	if n > 0 {
		u.markDirty()
	}
	u.mask.rebuild()
}
