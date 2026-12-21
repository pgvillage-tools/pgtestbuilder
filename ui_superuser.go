package main

import (
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// askSuperuser (1.5.0): after a login's checks, a superuser gets a warning with
// Continue as superuser, Show example script and Cancel. The DBA decides;
// continuing is recorded in the Log and the audit report. next continues the
// connection, retry reopens the login form.
func (u *appUI) askSuperuser(what string, c ConnSettings, info ServerInfo, retry, next func()) {
	if !info.Superuser {
		next()
		return
	}
	text := widget.NewLabel(fmt.Sprintf("The %s login %q is a superuser on %s.\n\n"+
		"A superuser can read and change everything on this server, also outside the schemas pgTestBuilder\n"+
		"needs: a mistake, such as a wrong target name or a copied function that writes elsewhere, then has\n"+
		"no limit. A login with only the rights pgTestBuilder needs is safer.\n\n"+
		"You may continue as superuser: it is recorded in the Log and the audit report.", what, c.User, c))
	var d dialog.Dialog
	cancel := widget.NewButtonWithIcon("Cancel", theme.CancelIcon(), func() {
		d.Hide()
		u.log(fmt.Sprintf("%s login %s is a superuser: login cancelled", capFirst(what), c.User))
		retry()
	})
	script := widget.NewButton("Show example script", func() { u.showLoginScript(what, c, info) })
	// 1.5.1: Continue has the focus, so a login with a superuser goes Enter-Enter
	cont := newEnterButton("Continue as superuser", theme.ConfirmIcon(), func() {
		d.Hide()
		u.superuserBy = osUser()
		u.log(fmt.Sprintf("⚠ %s login %s is a superuser: continuing as superuser (by %s)", capFirst(what), c.User, osUser()))
		next()
	})
	cont.Importance = widget.HighImportance
	d = dialog.NewCustomWithoutButtons("⚠ Superuser login",
		container.NewVBox(text, container.NewHBox(layout.NewSpacer(), cancel, script, cont)), u.w)
	d.Show()
	u.w.Canvas().Focus(cont)
}

// showLoginScript shows the example script for a login with minimal rights.
func (u *appUI) showLoginScript(what string, c ConnSettings, info ServerInfo) {
	src, tgt := c, ConnSettings{}
	same := true
	if what == "target" {
		src, tgt = u.src, c
		// the same server (cluster): one role serves both databases
		if u.srcInfo.SystemID != "" && info.SystemID != "" {
			same = u.srcInfo.SystemID == info.SystemID
		} else {
			same = sameDatabaseGuess(ConnSettings{Host: src.Host, Port: src.Port}, ConnSettings{Host: tgt.Host, Port: tgt.Port})
		}
	}
	script := minimalLoginScript(src, tgt, same)
	box := widget.NewMultiLineEntry()
	box.SetText(script)
	box.TextStyle = fyne.TextStyle{Monospace: true}
	box.Wrapping = fyne.TextWrapOff
	copyBtn := widget.NewButton("Copy to clipboard", func() { u.w.Clipboard().SetContent(script) })
	saveBtn := widget.NewButton("Save as...", func() {
		d := dialog.NewFileSave(func(wc fyne.URIWriteCloser, err error) {
			if err != nil || wc == nil {
				return
			}
			defer wc.Close()
			if _, err := wc.Write([]byte(script)); err != nil {
				dialog.ShowError(err, u.w)
				return
			}
			u.log("Saved the example login script to " + wc.URI().Path())
		}, u.w)
		d.SetFileName(exampleRole + "_login.sql")
		d.Show()
	})
	info0 := widget.NewLabel("An example: review it, set your own role name if you like, and run it as a superuser with psql.")
	d := dialog.NewCustom("Example: a login with minimal rights", "Close",
		container.NewBorder(info0, container.NewHBox(copyBtn, saveBtn), nil, nil, box), u.w)
	d.Resize(fyne.NewSize(1000, 700))
	d.Show()
}
