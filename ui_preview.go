package main

import (
	"context"
	"fmt"
	"math/rand/v2"
	"sort"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

var previewColWidths = []float32{210, 75, 85, 85, 65, 85, 85, 85, 0}

const (
	pvSortName     = "Name"
	pvSortSelected = "Selected rows"
	pvSortShare    = "% of source"
)

type previewView struct {
	u       *appUI
	info    *widget.Label
	staleLb *widget.Label
	sortBy  *widget.Select
	list    *widget.List
	rows    []*TableResult
	notices *widget.List
	res     *SelectionResult
	stale   bool
	root    fyne.CanvasObject
}

func newPreviewView(u *appUI) *previewView {
	pv := &previewView{u: u}
	bold := fyne.TextStyle{Bold: true}
	head := func(s string, a fyne.TextAlign) fyne.CanvasObject { return widget.NewLabelWithStyle(s, a, bold) }
	right := fyne.TextAlignTrailing

	// No word wrapping here: a wrapping label in the top area of a layout claims a
	// huge height in Fyne and pushes the table out of sight.
	pv.info = widget.NewLabel("Click Calculate to select the rows. Nothing is written: the source is read in one read-only snapshot.")
	pv.info.Truncation = fyne.TextTruncateEllipsis
	pv.staleLb = widget.NewLabelWithStyle("⚠ Settings changed after this calculation: click Calculate again.", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	pv.staleLb.Hide()
	pv.sortBy = widget.NewSelect([]string{pvSortName, pvSortSelected, pvSortShare}, nil)
	pv.sortBy.SetSelected(pvSortName)

	header := container.New(&colsLayout{widths: previewColWidths},
		head("Table", fyne.TextAlignLeading), head("Class", fyne.TextAlignLeading),
		head("Source", right), head("Selected", right), head("%", right),
		head("Chosen", right), head("Children", right), head("Parents", right), head("Notes", fyne.TextAlignLeading))

	pv.list = widget.NewList(
		func() int { return len(pv.rows) },
		func() fyne.CanvasObject {
			objs := make([]fyne.CanvasObject, len(previewColWidths))
			for i := range objs {
				align := fyne.TextAlignTrailing
				if i <= 1 || i == len(objs)-1 {
					align = fyne.TextAlignLeading
				}
				l := widget.NewLabelWithStyle("", align, fyne.TextStyle{})
				l.Truncation = fyne.TextTruncateEllipsis
				objs[i] = l
			}
			return container.New(&colsLayout{widths: previewColWidths}, objs...)
		},
		pv.updateRow,
	)
	pv.notices = widget.NewList(
		func() int {
			if pv.res == nil {
				return 0
			}
			return len(pv.res.Notices)
		},
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(id widget.ListItemID, o fyne.CanvasObject) {
			if pv.res != nil && id < len(pv.res.Notices) {
				n := pv.res.Notices[id]
				o.(*widget.Label).SetText(n.Table + ": " + n.Msg)
			}
		},
	)
	pv.sortBy.OnChanged = func(string) { pv.refresh() }

	tablePart := container.NewBorder(container.NewVBox(header, widget.NewSeparator()), nil, nil, nil, pv.list)
	noticePart := container.NewBorder(widget.NewLabelWithStyle("Notices", fyne.TextAlignLeading, bold), nil, nil, nil, pv.notices)
	split := container.NewVSplit(tablePart, noticePart)
	split.Offset = 0.72
	top := container.NewBorder(pv.staleLb, nil, nil, container.NewHBox(widget.NewLabel("Sort:"), pv.sortBy), pv.info)
	pv.root = container.NewBorder(top, nil, nil, nil, split)
	return pv
}

func (pv *previewView) updateRow(id widget.ListItemID, o fyne.CanvasObject) {
	if id >= len(pv.rows) {
		return
	}
	r := pv.rows[id]
	objs := o.(*fyne.Container).Objects
	set := func(i int, s string) { objs[i].(*widget.Label).SetText(s) }
	class := r.Class.Label()
	if r.Class == ClassDriving {
		class += " " + fmtPercent(r.Percent) + "%"
	}
	src := fmtCount(r.SourceRows)
	if !r.Exact && r.Class != ClassDriving {
		src = "~" + src
	}
	set(0, r.Name)
	set(1, class)
	set(2, src)
	set(3, fmtCount(r.Selected()))
	set(4, share(r.Selected(), r.SourceRows))
	set(5, fmtCount(r.Full+r.Driving))
	set(6, fmtCount(r.Child))
	set(7, fmtCount(r.Parent))
	var notes []string
	for _, n := range pv.res.Notices {
		if n.Table == r.Name {
			notes = append(notes, n.Msg)
		}
	}
	set(8, strings.Join(notes, " · "))
}

func share(part, whole int64) string {
	if whole <= 0 {
		return "-"
	}
	return strconv.FormatFloat(100*float64(part)/float64(whole), 'f', 1, 64)
}

func (pv *previewView) setResult(res *SelectionResult) {
	pv.res = res
	pv.stale = false
	pv.refresh()
}

func (pv *previewView) setStale() {
	if pv.res == nil || pv.stale {
		return
	}
	pv.stale = true
	pv.refresh()
}

func (pv *previewView) refresh() {
	if pv.list == nil || pv.res == nil {
		return
	}
	res := pv.res
	pv.rows = pv.rows[:0]
	for _, n := range res.Order {
		pv.rows = append(pv.rows, res.Tables[n])
	}
	sort.SliceStable(pv.rows, func(i, j int) bool {
		a, b := pv.rows[i], pv.rows[j]
		switch pv.sortBy.Selected {
		case pvSortSelected:
			return a.Selected() > b.Selected()
		case pvSortShare:
			return float64(a.Selected())/float64(max(a.SourceRows, 1)) > float64(b.Selected())/float64(max(b.SourceRows, 1))
		default:
			return a.Name < b.Name
		}
	})

	sel, src := res.Totals()
	text := fmt.Sprintf("Selected %s of ~%s rows (%s%%) in %d tables", fmtCount(sel), fmtCount(src), share(sel, src), len(res.Order))
	if len(res.Structure) > 0 {
		text += fmt.Sprintf(", %d structure only (%s)", len(res.Structure), namesText(res.Structure))
	}
	if len(res.Ignored) > 0 {
		text += fmt.Sprintf(", %d ignored (%s)", len(res.Ignored), namesText(res.Ignored))
	}
	text += fmt.Sprintf(".  Seed %d · %d down / %d up rounds · %s", res.Seed, res.DownRounds, res.UpRounds,
		res.Duration.Round(time.Millisecond))
	if pv.stale {
		pv.staleLb.Show()
	} else {
		pv.staleLb.Hide()
	}
	pv.root.Refresh() // re-layout after showing or hiding the line
	pv.info.SetText(text)
	pv.list.Refresh()
	pv.notices.Refresh()
}

// ---------------------------------------------------------------- calculate

func (u *appUI) onCalculate() {
	if u.calcCancel != nil {
		dlogf("action", "", "Calculate: Cancel clicked")
		u.calcCancel() // the button says Cancel while running
		return
	}
	if u.cat == nil || u.prof == nil {
		return
	}
	if err := u.seed.Validate(); err != nil {
		dialog.ShowError(fmt.Errorf("seed: %w", err), u.w)
		return
	}
	var seed uint64
	if s := strings.TrimSpace(u.seed.Text); s != "" {
		seed, _ = strconv.ParseUint(s, 10, 64)
	} else {
		seed = rand.Uint64() % 1_000_000_000 // short enough to type over
	}
	x, err := NewSelector(u.cat, u.graph, u.prof, u.choices, seed, "pg_temp")
	if err != nil {
		dialog.ShowError(err, u.w)
		return
	}
	// temporary source indexes first, when they would help (ui_srcidx.go)
	u.withSourceIndexes(x, "Calculate", func() { u.runCalculate(x, seed) })
}

func (u *appUI) runCalculate(x *Selector, seed uint64) {
	ctx, cancel := context.WithCancel(context.Background())
	u.calcCancel = cancel
	u.calcBtn.SetText("Cancel")
	u.progress.SetValue(0)
	dlogBeginRun("calculate")
	u.log(fmt.Sprintf("Calculating the selection (seed %d) ...", seed))
	start := time.Now()
	x.SetSlowLog(func(s string) { u.log("Slow: " + s) })
	x.SetProgress(func(s string) {
		fyne.Do(func() {
			u.status.SetText(s)
			// no total is known in advance: show a slowly filling bar
			u.progress.SetValue(1 - 1/(1+time.Since(start).Seconds()/10))
		})
	})
	src := u.src

	go func() {
		res, err := RunSelection(ctx, src, x)
		// Check this before cancel() below: cancel() itself marks ctx as cancelled.
		cancelled := ctx.Err() != nil
		outcome := "done"
		switch {
		case cancelled:
			outcome = "cancelled"
		case err != nil:
			outcome = "failed"
			dlog("error", "", -1, -1, "Calculate failed: "+err.Error())
		}
		total := time.Since(start)
		fyne.Do(func() {
			defer dlogEndRun(outcome, total, runPhases(res, nil))
			cancel()
			u.calcCancel = nil
			u.calcBtn.SetText("Calculate")
			u.progress.SetValue(0)
			switch {
			case cancelled:
				u.status.SetText("Cancelled")
				u.log("Calculation cancelled")
			case err != nil:
				u.status.SetText("Failed")
				u.log("Calculation failed: " + err.Error())
				dialog.ShowError(err, u.w)
			default:
				u.progress.SetValue(1)
				sel, srcRows := res.Totals()
				u.status.SetText(fmt.Sprintf("Selected %s of ~%s rows", fmtCount(sel), fmtCount(srcRows)))
				u.log(fmt.Sprintf("Selection: %s of ~%s rows in %d tables, seed %d, %s",
					fmtCount(sel), fmtCount(srcRows), len(res.Order), res.Seed, res.Duration.Round(time.Millisecond)))
				for _, n := range res.Notices {
					u.log("  " + n.Table + ": " + n.Msg)
				}
				u.log("Selection phases: " + PhasesText(res.Phases))
				u.preview.setResult(res)
				u.tabs.Select(u.previewTab)
			}
		})
	}()
}
