package main

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

// ProblemsFirst: errors, then warnings, then the passed checks, each in their
// own order.
func (cs Checks) ProblemsFirst() Checks {
	var out Checks
	for _, l := range []CheckLevel{CheckError, CheckWarn, CheckOK} {
		for _, c := range cs {
			if c.Level == l {
				out = append(out, c)
			}
		}
	}
	return out
}

// showChecks (1.5.0) shows the checks of a login compactly: warnings and errors
// first, the passed checks folded into one line with Show all. When every check
// passed there is no window: the status line says so, and the Log has every
// check in full. done runs after the window is closed (or at once).
func (u *appUI) showChecks(title string, cs Checks, done func()) {
	if done == nil {
		done = func() {}
	}
	if !cs.HasWarning() && !cs.HasError() {
		u.status.SetText(fmt.Sprintf("%s: all %d passed", title, len(cs)))
		done()
		return
	}
	box := container.NewVBox()
	var d dialog.Dialog
	var scroll *container.Scroll
	var hFolded, hOpen float32 // the height of the list folded and unfolded
	for _, c := range cs.ProblemsFirst() {
		if c.Level == CheckOK {
			continue
		}
		l := widget.NewLabel([]string{"✓ ", "⚠ ", "✗ "}[c.Level] + c.Msg)
		l.Wrapping = fyne.TextWrapWord
		box.Add(l)
	}
	var passed []string
	for _, c := range cs {
		if c.Level == CheckOK {
			passed = append(passed, "✓ "+c.Msg)
		}
	}
	if len(passed) > 0 {
		all := widget.NewLabel(strings.Join(passed, "\n"))
		all.Wrapping = fyne.TextWrapWord
		all.Hide()
		var toggle *widget.Button
		toggle = widget.NewButton("Show all", func() {
			h := hOpen
			if all.Visible() {
				all.Hide()
				toggle.SetText("Show all")
				h = hFolded
			} else {
				all.Show()
				toggle.SetText("Hide")
			}
			// the window grows with the list, so nothing scrolls out of view
			scroll.SetMinSize(fyne.NewSize(720, h))
			d.Resize(fyne.NewSize(780, h+130))
		})
		box.Add(container.NewBorder(nil, nil, nil, toggle, widget.NewLabel(fmt.Sprintf("✓ %d other checks passed", len(passed)))))
		box.Add(all)
	}
	// a scroll box has almost no height of its own: give it room for its lines
	// (a wrapped line counts twice), at most 420 points
	lines := 0
	for _, c := range cs {
		if c.Level != CheckOK {
			lines += 1 + len(c.Msg)/80
		}
	}
	if len(passed) > 0 {
		lines += 2
	}
	hFolded = float32(min(420, 30+lines*36))
	hOpen = float32(min(620, 30+lines*36+len(passed)*34))
	scroll = container.NewVScroll(box)
	scroll.SetMinSize(fyne.NewSize(720, hFolded))
	d = dialog.NewCustom(title, "OK", scroll, u.w)
	d.SetOnClosed(done)
	d.Show()
}
