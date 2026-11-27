package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
)

// Temporary source indexes in the window (srcidx.go has the rules). Before the
// selection of a Calculate or Build the helpful indexes are listed, missing and
// existing ones: a tick means "there for this run", so they can be created or
// dropped per run (to compare with and without). Ours stay until the Build is
// done, another source is chosen, pgTestBuilder closes, or "Drop temporary
// indexes" is clicked (the button in the bottom bar, shown while they exist).

// withSourceIndexes checks the source for helpful indexes and asks; then run()
// continues the Calculate or Build that was clicked (action names it on the
// buttons). Cancel in the question stops it; an error in the check does not.
func (u *appUI) withSourceIndexes(x *Selector, action string, run func()) {
	if u.srcIdxNoAsk {
		run() // "Don't ask again in this session": the indexes stay as they are
		return
	}
	src, cat := u.src, u.cat
	var last *SelectionResult // the previous Calculate: exact shares and step times
	if u.preview != nil {
		last = u.preview.res
	}
	done := u.busy("Checking the source...", "Indexes that would speed up the selection")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var rep *SourceIndexReport
		conn, err := connect(ctx, src)
		if err == nil {
			rep, err = FindSourceIndexes(ctx, conn, cat, x, last)
			conn.Close(context.Background())
		}
		fyne.Do(func() {
			done()
			if err != nil {
				u.log("Temporary source indexes: the check failed, running without a change: " + err.Error())
				run()
				return
			}
			missing := 0
			for _, p := range rep.Proposals {
				if !p.Exists {
					missing++
				}
			}
			if missing == 0 {
				// nothing to decide: none would help, or all are there already (e.g.
				// created for the Calculate before this Build); dropping them is
				// the button "Drop temporary indexes"
				if n := len(rep.Proposals); n > 0 {
					u.log(fmt.Sprintf("Temporary source indexes: all %d helpful index(es) are there; %s uses them", n, strings.ToLower(action)))
				}
				run()
				return
			}
			u.askSourceIndexes(rep, action, run)
		})
	}()
}

// ours: the index was created in this session.
func (u *appUI) ours(s *SourceIndex) bool {
	for _, o := range u.srcIdx {
		if o.Schema == s.Schema && o.Name == s.Name {
			return true
		}
	}
	return false
}

func (u *appUI) askSourceIndexes(rep *SourceIndexReport, action string, run func()) {
	var d dialog.Dialog
	intro := "These indexes would speed up the selection: the steps that look up child rows by their foreign key read\n" +
		"less than 2% of these large tables, which without an index is still a full scan (with a larger share PostgreSQL\n" +
		"reads the whole table anyway, so those are not listed). A tick means: there for this " + action + ". Missing ones are created with\n" +
		"CREATE INDEX CONCURRENTLY (no write locks), unticked ones of pgTestBuilder are dropped. They stay until the\n" +
		"Build is done or pgTestBuilder closes. Whether the source may be changed is your decision."
	if rep.Standby {
		intro = "These indexes would speed up the selection, but the source is a standby (read-only):\n" +
			"they cannot be created here. Copy the SQL to create them on the primary, or continue without them."
	}
	type item struct {
		p      *SourceIndex
		check  *widget.Check
		change bool // may be created or dropped by this login
	}
	items := make([]*item, len(rep.Proposals))
	main := widget.NewButton(action, nil)
	plan := func() (create, drop []*SourceIndex) {
		for _, it := range items {
			if it == nil || !it.change {
				continue
			}
			switch {
			case it.check.Checked && !it.p.Exists:
				create = append(create, it.p)
			case !it.check.Checked && it.p.Exists:
				drop = append(drop, it.p)
			}
		}
		return
	}
	update := func() {
		create, drop := plan()
		var parts []string
		if len(create) > 0 {
			parts = append(parts, fmt.Sprintf("create %d", len(create)))
		}
		if len(drop) > 0 {
			parts = append(parts, fmt.Sprintf("drop %d", len(drop)))
		}
		if len(parts) == 0 {
			main.SetText(action)
		} else {
			main.SetText(action + ": " + strings.Join(parts, ", "))
		}
	}
	rows := container.NewVBox()
	for i, p := range rep.Proposals {
		state := "missing"
		switch {
		case p.Exists && u.ours(p):
			state = "exists (created in this session)"
		case p.Exists:
			state = "exists (a pgTestBuilder index from before)"
		}
		change := p.CanMake && !rep.Standby
		if !change && !rep.Standby {
			state += "; the login is not the owner of the table: advice only"
		}
		label := fmt.Sprintf("%s   %s rows   %s   %s", p.Label(), fmtCount(p.Rows), p.ShareText(), strings.Join(p.Via, ", "))
		if p.Saved > 0 {
			label += fmt.Sprintf("   last Calculate: %s in these steps", p.Saved.Round(100*time.Millisecond))
		}
		label += "   " + state
		c := widget.NewCheck(label, nil)
		items[i] = &item{p: p, check: c, change: change}
		c.SetChecked(p.Exists || change)
		if !change {
			c.Disable()
		}
		rows.Add(c)
	}
	for _, it := range items {
		it.check.OnChanged = func(bool) { update() }
	}
	update()
	scroll := container.NewVScroll(rows)
	scroll.SetMinSize(fyne.NewSize(860, min(float32(40*len(items)), 300)))
	noAsk := widget.NewCheck("Don't ask again in this session (the indexes then stay as they are)", nil)

	proceed := func(create, drop []*SourceIndex) {
		d.Hide()
		u.srcIdxNoAsk = noAsk.Checked
		if noAsk.Checked {
			u.log("Temporary source indexes: not asked again in this session")
		}
		if len(create) == 0 && len(drop) == 0 {
			run()
			return
		}
		u.applySourceIndexes(create, drop, run)
	}
	cancelBtn := widget.NewButton("Cancel", func() {
		d.Hide()
		u.log(action + " cancelled in the question about temporary source indexes")
	})
	copySQL := widget.NewButton("Copy SQL", func() {
		u.w.Clipboard().SetContent(SourceIndexSQL(rep.Proposals))
		u.status.SetText(fmt.Sprintf("Copied the SQL of %d indexes to the clipboard", len(rep.Proposals)))
	})
	without := widget.NewButton(action+" without indexes", func() {
		var drop []*SourceIndex
		var missing []*SourceIndex
		for _, it := range items {
			if it.p.Exists && it.change {
				drop = append(drop, it.p)
			}
			if !it.p.Exists {
				missing = append(missing, it.p)
			}
		}
		if len(missing) > 0 {
			u.log("Index advice:\n" + SourceIndexSQL(missing))
		}
		proceed(nil, drop)
	})
	main.OnTapped = func() {
		create, drop := plan()
		proceed(create, drop)
	}
	main.Importance = widget.HighImportance
	bottom := container.NewVBox(noAsk)
	if strings.TrimSpace(u.seed.Text) == "" {
		bottom.Add(widget.NewLabel("To compare with and without indexes, fill in a fixed seed (the Seed field): " +
			"otherwise each run selects other rows."))
	}
	body := container.NewBorder(widget.NewLabel(intro), bottom, nil, nil, scroll)
	d = dialog.NewCustomWithoutButtons(fmt.Sprintf("Temporary indexes on the source (%d)", len(rep.Proposals)),
		container.NewBorder(nil, container.NewHBox(layout.NewSpacer(), cancelBtn, copySQL, without, main), nil, nil, body), u.w)
	d.Show()
}

// applySourceIndexes drops and creates (with a progress window; Cancel stops
// after the current index), then run() continues the Calculate or Build.
func (u *appUI) applySourceIndexes(create, drop []*SourceIndex, run func()) {
	src := u.src
	ctx, cancel := context.WithCancel(context.Background())
	status := widget.NewLabel("Starting ...")
	bar := widget.NewProgressBar()
	cancelBtn := widget.NewButton("Cancel", func() { cancel() })
	d := dialog.NewCustomWithoutButtons("Temporary source indexes",
		container.NewVBox(status, bar, container.NewHBox(layout.NewSpacer(), cancelBtn)), u.w)
	d.Show()
	start := time.Now()
	for _, s := range drop {
		if s.src.Host == "" {
			s.src = src
		}
	}
	go func() {
		var dropErr error
		if len(drop) > 0 {
			fyne.Do(func() { status.SetText(fmt.Sprintf("Dropping %d index(es) ...", len(drop))) })
			dropErr = DropSourceIndexes(src, drop)
		}
		created, err := CreateSourceIndexes(ctx, src, create, func(i int, s *SourceIndex) {
			fyne.Do(func() {
				status.SetText(fmt.Sprintf("Creating %d/%d: %s (%s rows)", i+1, len(create), s.Label(), fmtCount(s.Rows)))
				bar.SetValue(float64(i) / float64(max(len(create), 1)))
			})
		})
		cancelled := ctx.Err() != nil
		cancel()
		fyne.Do(func() {
			d.Hide()
			if len(drop) > 0 {
				if dropErr != nil {
					u.log(fmt.Sprintf("Temporary source indexes: dropping failed (%v); drop them yourself:\n%s", dropErr, dropList(drop)))
				} else {
					u.forgetSourceIndexes(drop)
					u.log(fmt.Sprintf("Source restored: %d temporary index(es) dropped for this run: %s", len(drop), indexNames(drop)))
				}
			}
			u.srcIdx = append(u.srcIdx, created...)
			if len(created) > 0 {
				names := make([]string, len(created))
				for i, s := range created {
					names[i] = fmt.Sprintf("%s on %s (%s)", s.Name, s.Label(), s.Created.Round(100*time.Millisecond))
				}
				u.log(fmt.Sprintf("Source changed temporarily: %d index(es) created in %s: %s. They stay until the Build is done "+
					"or pgTestBuilder closes", len(created), time.Since(start).Round(100*time.Millisecond), strings.Join(names, ", ")))
			}
			u.updateSrcIdxBtn()
			switch {
			case cancelled:
				u.log("Creating temporary source indexes cancelled; the selection runs with the ones there now")
			case err != nil:
				u.log("Temporary source indexes: " + err.Error() + "; the selection runs with the ones there now")
				dialog.ShowError(fmt.Errorf("%w\n\nThe selection runs with the indexes there now.", err), u.w)
			}
			run()
		})
	}()
}

func indexNames(list []*SourceIndex) string {
	n := make([]string, len(list))
	for i, s := range list {
		n[i] = s.Name
	}
	return strings.Join(n, ", ")
}

// forgetSourceIndexes removes dropped indexes from this session's lists.
func (u *appUI) forgetSourceIndexes(dropped []*SourceIndex) {
	gone := map[string]bool{}
	for _, s := range dropped {
		gone[s.Schema+"."+s.Name] = true
	}
	keep := func(list []*SourceIndex) []*SourceIndex {
		var out []*SourceIndex
		for _, s := range list {
			if !gone[s.Schema+"."+s.Name] {
				out = append(out, s)
			}
		}
		return out
	}
	u.srcIdx, u.srcIdxKept = keep(u.srcIdx), keep(u.srcIdxKept)
}

// updateSrcIdxBtn shows "Drop temporary indexes (N)" while there are any.
func (u *appUI) updateSrcIdxBtn() {
	if u.srcIdxBtn == nil {
		return
	}
	n := len(u.srcIdx) + len(u.srcIdxKept)
	if n == 0 {
		u.srcIdxBtn.Hide()
		return
	}
	u.srcIdxBtn.SetText(fmt.Sprintf("Drop temporary indexes (%d)", n))
	u.srcIdxBtn.Show()
}

// onDropSourceIndexes: the button; drops ours and the kept leftovers.
func (u *appUI) onDropSourceIndexes() {
	list := append(append([]*SourceIndex(nil), u.srcIdx...), u.srcIdxKept...)
	if len(list) == 0 {
		u.updateSrcIdxBtn()
		return
	}
	names := make([]string, len(list))
	for i, s := range list {
		names[i] = s.Schema + "." + s.Name + " on " + s.Rel
	}
	dialog.ShowConfirm("Drop temporary indexes",
		fmt.Sprintf("Drop these %d temporary index(es) of pgTestBuilder on the source (DROP INDEX CONCURRENTLY)?\n\n%s",
			len(list), strings.Join(firstN(names, 15), "\n")),
		func(ok bool) {
			if !ok {
				return
			}
			kept := u.srcIdxKept
			u.srcIdxKept = nil
			u.srcIdxNoAsk = false // ask again at the next Calculate or Build
			u.dropSourceIndexes(func() {
				if len(kept) == 0 {
					return
				}
				go func() {
					err := DropSourceIndexes(kept[0].src, kept)
					fyne.Do(func() {
						if err != nil {
							u.log("Dropping the kept temporary source indexes failed: " + err.Error())
							u.srcIdxKept = kept
						} else {
							u.log(fmt.Sprintf("Source restored: %d kept temporary index(es) dropped", len(kept)))
						}
						u.updateSrcIdxBtn()
					})
				}()
			})
		}, u.w)
}

// dropSourceIndexes drops this session's temporary indexes in the background;
// then() (may be nil) runs afterwards on the window thread.
func (u *appUI) dropSourceIndexes(then func()) {
	list := u.srcIdx
	if len(list) == 0 {
		if then != nil {
			then()
		}
		return
	}
	u.srcIdx = nil
	// the indexes are gone: "Don't ask again" was about keeping them, so ask again
	if u.srcIdxNoAsk {
		u.srcIdxNoAsk = false
		u.log("Temporary source indexes: the next Calculate or Build asks again")
	}
	src := list[0].src // where they were made (the source may have changed since)
	go func() {
		t0 := time.Now()
		err := DropSourceIndexes(src, list)
		fyne.Do(func() {
			if err != nil {
				u.log(fmt.Sprintf("Temporary source indexes: dropping failed (%v); drop them yourself:\n%s", err, dropList(list)))
			} else {
				u.log(fmt.Sprintf("Source restored: %d temporary index(es) dropped in %s", len(list), time.Since(t0).Round(100*time.Millisecond)))
			}
			u.updateSrcIdxBtn()
			if then != nil {
				then()
			}
		})
	}()
}

func dropList(list []*SourceIndex) string {
	var b strings.Builder
	for _, s := range list {
		b.WriteString(s.DropSQL() + ";\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// checkLeftoverIndexes: after connecting, nibptb_ indexes on the source that
// this session did not make were left by a crash (or by another user's run):
// ask whether to drop them.
func (u *appUI) checkLeftoverIndexes() {
	src, cat := u.src, u.cat
	if cat == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		conn, err := connect(ctx, src)
		if err != nil {
			return
		}
		list, err := LeftoverSourceIndexes(ctx, conn, cat.SchemaList())
		conn.Close(context.Background())
		if err != nil || len(list) == 0 {
			return
		}
		for _, s := range list {
			s.src = src
		}
		fyne.Do(func() {
			names := make([]string, len(list))
			for i, s := range list {
				names[i] = s.Schema + "." + s.Name + " on " + s.Rel
			}
			u.log(fmt.Sprintf("Temporary source indexes found that this session did not create (a crash, or another run): %s",
				strings.Join(names, ", ")))
			dialog.ShowConfirm("Temporary indexes on the source",
				fmt.Sprintf("The source has %d temporary index(es) of pgTestBuilder that this session did not create:\n\n%s\n\n"+
					"They are left by a run that did not finish (e.g. a crash), or belong to a run of someone else that is "+
					"still going. Drop them now (DROP INDEX CONCURRENTLY)?", len(list), strings.Join(firstN(names, 15), "\n")),
				func(ok bool) {
					if !ok {
						u.srcIdxKept = append(u.srcIdxKept, list...)
						u.updateSrcIdxBtn()
						u.log("Temporary source indexes left in place; \"Drop temporary indexes\" next to Calculate drops them later")
						return
					}
					go func() {
						err := DropSourceIndexes(src, list)
						fyne.Do(func() {
							if err != nil {
								u.log("Dropping the left temporary source indexes failed: " + err.Error())
								dialog.ShowError(err, u.w)
								return
							}
							u.log(fmt.Sprintf("Source restored: %d left temporary index(es) dropped", len(list)))
						})
					}()
				}, u.w)
		})
	}()
}
