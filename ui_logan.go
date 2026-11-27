package main

import (
	"fmt"
	"path/filepath"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/widget"
)

// The log analyser window (logan.go does the analysis).

// onLogAnalyser: the button in the Log tab. With a detailed log in this
// session that file is analysed; otherwise the user picks a log file.
func (u *appUI) onLogAnalyser() {
	if u.dlogFile != nil {
		u.dlogFile.Flush()
		u.analyseLog(u.dlogFile.path)
		return
	}
	d := dialog.NewFileOpen(func(rc fyne.URIReadCloser, err error) {
		if err != nil || rc == nil {
			return
		}
		path := rc.URI().Path()
		rc.Close()
		u.analyseLog(path)
	}, u.w)
	d.SetFilter(storage.NewExtensionFileFilter([]string{".log"}))
	if l, err := storage.ListerForURI(storage.NewFileURI(u.logsDir())); err == nil {
		d.SetLocation(l)
	}
	d.Show()
}

// analyseLog reads the file (in the background) and opens the window.
func (u *appUI) analyseLog(path string) {
	done := u.busy("Analysing the log...", filepath.Base(path))
	go func() {
		a, err := AnalyseLogFile(path)
		fyne.Do(func() {
			done()
			if err != nil {
				u.log("Log analyser: " + err.Error())
				dialog.ShowError(fmt.Errorf("the log could not be analysed: %w", err), u.w)
				return
			}
			u.log(fmt.Sprintf("Log analyser: %s (%s lines, %d runs, %d errors)", path, fmtCount(int64(a.Lines)), len(a.Runs), len(a.Errors)))
			u.showLogAnalysis(a)
		})
	}()
}

func monoText(s string) *widget.Label {
	l := widget.NewLabelWithStyle(s, fyne.TextAlignLeading, fyne.TextStyle{Monospace: true})
	return l
}

func (u *appUI) showLogAnalysis(a *LogAnalysis) {
	w := u.a.NewWindow("Log analyser – " + filepath.Base(a.Path))
	runs := a.RunNames()
	pick := func(onChange func(string)) *widget.Select {
		s := widget.NewSelect(runs, onChange)
		if len(runs) > 0 {
			s.SetSelected(runs[len(runs)-1])
		}
		return s
	}

	// Overview
	overview := container.NewScroll(monoText(a.OverviewText()))

	// Where the time went
	timeText := monoText("")
	timeRun := pick(func(n string) {
		if r := a.Run(n); r != nil {
			timeText.SetText(r.TimeText())
		}
	})
	timeTab := container.NewBorder(container.NewHBox(widget.NewLabel("Run:"), timeRun), nil, nil, nil, container.NewScroll(timeText))

	// Tables
	tablesText := monoText("")
	var tablesRun, tablesSort *widget.Select
	tablesFilter := widget.NewEntry()
	tablesFilter.SetPlaceHolder("Filter by table name")
	refreshTables := func() {
		if tablesRun == nil || tablesSort == nil {
			return
		}
		if r := a.Run(tablesRun.Selected); r != nil {
			tablesText.SetText(r.TablesText(tablesSort.Selected, tablesFilter.Text))
		} else {
			tablesText.SetText("No run.")
		}
	}
	tablesSort = widget.NewSelect(TableSorts, func(string) { refreshTables() })
	tablesSort.SetSelected(SortTableTotal)
	tablesRun = pick(func(string) { refreshTables() })
	tablesFilter.OnChanged = func(string) { refreshTables() }
	refreshTables()
	tablesTab := container.NewBorder(
		container.NewBorder(nil, nil, container.NewHBox(widget.NewLabel("Run:"), tablesRun, widget.NewLabel("Sort by:"), tablesSort), nil, tablesFilter),
		nil, nil, nil, container.NewScroll(tablesText))

	// SQL, errors
	sqlTab := container.NewScroll(monoText(a.SQLText()))
	errorsTab := container.NewScroll(monoText(a.ErrorsText()))

	// Compare
	cmpText := monoText("")
	var runA, runB *widget.Select
	refreshCmp := func() {
		if runA == nil || runB == nil {
			return
		}
		cmpText.SetText(CompareText(a.Run(runA.Selected), a.Run(runB.Selected)))
	}
	runA = widget.NewSelect(runs, func(string) { refreshCmp() })
	runB = widget.NewSelect(runs, func(string) { refreshCmp() })
	if len(runs) >= 2 {
		runA.SetSelected(runs[len(runs)-2])
	}
	if len(runs) >= 1 {
		runB.SetSelected(runs[len(runs)-1])
	}
	refreshCmp()
	cmpTab := container.NewBorder(container.NewHBox(widget.NewLabel("Run A:"), runA, widget.NewLabel("Run B:"), runB), nil, nil, nil,
		container.NewScroll(cmpText))

	tabs := container.NewAppTabs(
		container.NewTabItem("Overview", overview),
		container.NewTabItem("Where the time went", timeTab),
		container.NewTabItem("Tables", tablesTab),
		container.NewTabItem("SQL", sqlTab),
		container.NewTabItem(fmt.Sprintf("Errors (%d)", len(a.Errors)), errorsTab),
		container.NewTabItem("Compare runs", cmpTab),
	)

	saved := widget.NewLabel("")
	var openBtn *widget.Button
	var pdfPath string
	openBtn = widget.NewButton("Open report", func() { u.openPath(pdfPath) })
	openBtn.Disable()
	saveBtn := widget.NewButton("Save report", func() {
		p, err := a.WriteReport(u.logsDir())
		if err != nil {
			dialog.ShowError(fmt.Errorf("the report could not be saved: %w", err), w)
			return
		}
		pdfPath = p
		saved.SetText("Saved: " + p + " (and .md)")
		u.log("Log analysis saved: " + p + " (also as .md)")
		openBtn.Enable()
	})
	saveBtn.Importance = widget.HighImportance
	closeBtn := widget.NewButton("Close", func() { w.Close() })
	bottom := container.NewBorder(nil, nil, nil, container.NewHBox(saveBtn, openBtn, closeBtn), saved)

	w.SetContent(container.NewBorder(nil, bottom, nil, nil, tabs))
	w.Resize(fyne.NewSize(1100, 720))
	w.Show()
}
