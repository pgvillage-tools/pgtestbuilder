package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
)

// The detailed log in the window (see dlog.go): a checkbox in the Log tab,
// off at every start; one file per session in logs/ of the data folder, deleted
// when the program closes unless the user keeps it.

func (u *appUI) logsDir() string { return filepath.Join(u.data.Dir, "logs") }

// setDetailLog switches the detailed log on or off (the checkbox).
func (u *appUI) setDetailLog(on bool) {
	if !on {
		if dlogActive() {
			dlogf("info", "", "detailed log switched off")
			dlogCur.Store(nil)
			u.log("Detailed log switched off; the file stays until pgTestBuilder closes: " + u.dlogFile.path)
			u.dlogLabel.SetText("Off. File of this session: " + u.dlogFile.path)
		}
		return
	}
	if u.dlogFile == nil {
		l, err := openDetailLog(detailLogName(u.logsDir(), time.Now()))
		if err != nil {
			u.dlogCheck.SetChecked(false)
			u.log("Detailed log could not be started: " + err.Error())
			dialog.ShowError(fmt.Errorf("the detailed log could not be started: %w", err), u.w)
			return
		}
		u.dlogFile = l
	}
	dlogCur.Store(u.dlogFile)
	u.dlogStartInfo()
	u.dlogLabel.SetText("Detailed log: " + u.dlogFile.path)
	u.log("Detailed log on: " + u.dlogFile.path + " (deleted when pgTestBuilder closes, unless you keep it)")
}

// dlogStartInfo writes what explains the rest of the file.
func (u *appUI) dlogStartInfo() {
	lines := []string{"data folder: " + u.data.Dir + " (" + u.data.Why + ")"}
	if u.prof != nil {
		lines = append(lines, "profile: "+u.profilePath())
	}
	if u.policy != nil {
		lines = append(lines, fmt.Sprintf("masking policy: %s (fingerprint %s)", u.policy.Path, policyFingerprint(u.policy)),
			"locales: "+localeSummary(u.policy.Locales))
	}
	if u.src.IsSet() && u.cat != nil {
		lines = append(lines, fmt.Sprintf("source: %s, %s %s, %s, %d tables, %d foreign keys",
			u.src, schemaWord(u.src.Schema), u.src.Schema, u.srcInfo.Product, len(u.cat.Names), len(u.cat.FKs)))
	} else {
		lines = append(lines, "source: not connected yet")
	}
	if u.tgtOK {
		lines = append(lines, fmt.Sprintf("target: %s, %s %s", u.tgt, schemaWord(u.tgt.Schema), u.tgt.Schema))
	}
	dlogStartInfo(lines...)
}

// openDetailLog opens the file of this session, or the logs folder.
func (u *appUI) openDetailLog() {
	if u.dlogFile != nil {
		u.openPath(u.dlogFile.path) // written at least every second
		return
	}
	dir := u.logsDir()
	if err := mkdirData(dir); err != nil {
		dialog.ShowError(err, u.w)
		return
	}
	u.openPath(dir)
}

// askDetailLog asks, when this session has a detailed log, whether to keep the
// file; then next() continues closing (it is not called on Cancel).
func (u *appUI) askDetailLog(next func()) {
	if u.dlogFile == nil {
		next()
		return
	}
	var d interface{ Hide() }
	path := u.dlogFile.path
	text := widget.NewLabel(fmt.Sprintf("Detailed logging was used in this session (%s, %s).\n"+
		"The log file is deleted when pgTestBuilder closes:\n%s", fmtBytes(u.dlogFile.Size()), u.dlogFile.RunsText(), path))
	cancel := widget.NewButton("Cancel", func() { d.Hide() })
	keep := widget.NewButton("Keep the log file", func() {
		d.Hide()
		u.finishDetailLog(true)
		next()
	})
	del := widget.NewButton("Close and delete", func() {
		d.Hide()
		u.finishDetailLog(false)
		next()
	})
	del.Importance = widget.HighImportance
	// the analyser first: closing stops here, the user closes again afterwards
	analyse := widget.NewButton("Log analyser", func() {
		d.Hide()
		u.onLogAnalyser()
	})
	dd := dialog.NewCustomWithoutButtons("Detailed log",
		container.NewVBox(text, container.NewHBox(layout.NewSpacer(), cancel, analyse, keep, del)), u.w)
	d = dd
	dd.Show()
}

// finishDetailLog closes the file and deletes it unless kept. After this the
// session has no detailed log any more (Cancel in a later question starts none).
func (u *appUI) finishDetailLog(keep bool) {
	l := u.dlogFile
	if l == nil {
		return
	}
	if keep {
		dlogf("info", "", "pgTestBuilder closes; the file is kept")
	}
	l.Close()
	u.dlogFile = nil
	if !keep {
		os.Remove(l.path)
	}
	if u.dlogCheck != nil {
		u.dlogCheck.OnChanged = nil
		u.dlogCheck.SetChecked(false)
		u.dlogCheck.OnChanged = u.setDetailLog
	}
}

// quit closes the window (the detailed log question was asked before).
func (u *appUI) quit() {
	if len(u.srcIdx) > 0 {
		// temporary source indexes are dropped before the program ends
		done := u.busy("Dropping temporary source indexes...", fmt.Sprintf("%d index(es) on the source", len(u.srcIdx)))
		u.dropSourceIndexes(func() {
			done()
			u.quit()
		})
		return
	}
	u.finishDetailLog(true) // only reached with a file when the question was skipped: keep it
	u.w.Close()
}
