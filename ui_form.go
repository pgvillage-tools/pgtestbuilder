package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// formDialog (1.5.0) is a dialog with Cancel and an OK button that stays open
// when the input is not complete: onOK gets say, which shows the message in red
// above the buttons, and returns true to close the dialog. The same way as the
// Build confirmation: a problem never closes the window or loses the input.
func formDialog(w fyne.Window, title, okText string, body fyne.CanvasObject,
	onOK func(say func(string)) bool) dialog.Dialog {
	problem := widget.NewLabel("")
	problem.Importance = widget.DangerImportance
	problem.Wrapping = fyne.TextWrapWord
	problem.Hide()
	say := func(text string) {
		problem.SetText(capFirst(text))
		problem.Show()
	}
	var d dialog.Dialog
	cancel := widget.NewButtonWithIcon("Cancel", theme.CancelIcon(), func() { d.Hide() })
	ok := widget.NewButtonWithIcon(okText, theme.ConfirmIcon(), func() {
		problem.Hide()
		if onOK(say) {
			d.Hide()
		}
	})
	ok.Importance = widget.HighImportance
	d = dialog.NewCustomWithoutButtons(title,
		container.NewBorder(nil, container.NewVBox(problem, container.NewCenter(container.NewHBox(cancel, ok))), nil, nil, body), w)
	return d
}
