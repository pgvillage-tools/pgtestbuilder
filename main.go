package main

import (
	"os"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
)

func main() {
	// With a command (run, help, version) there is no window: see cli.go.
	if isCommandLine(os.Args[1:]) {
		os.Exit(runCommandLine(os.Args[1:]))
	}
	a := app.NewWithID("nl.nibble-it.pgtestbuilder")
	a.SetIcon(appIcon)
	w := a.NewWindow("pgTestBuilder " + version)
	u := newUI(a, w)
	w.SetContent(u.build())
	w.SetMainMenu(u.mainMenu()) // Help → About (ui_about.go)
	u.logDataDir()
	w.Resize(fyne.NewSize(1250, 780))
	w.SetCloseIntercept(u.onClose)
	w.Show()
	u.showSourceLogin(true) // source login popup on startup
	a.Run()
}
