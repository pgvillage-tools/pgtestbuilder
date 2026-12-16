package main

import (
	"fmt"
	"path/filepath"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"pgTestBuilder/internal/nibbler"
)

// mainMenu: Help with the user manual (manual.go) and About. On macOS it is in the
// menu bar at the top of the screen, on Windows and Linux a menu row in the window.
func (u *appUI) mainMenu() *fyne.MainMenu {
	return fyne.NewMainMenu(
		fyne.NewMenu("Help",
			fyne.NewMenuItem("User manual", func() { u.openManual(manualStart) }),
			fyne.NewMenuItem("Masking", func() { u.openManual(manualMasking) }),
			fyne.NewMenuItem("Command line", func() { u.openManual(manualCLI) }),
			fyne.NewMenuItem("Documentation site (latest version)", u.onlineManual),
			fyne.NewMenuItemSeparator(),
			fyne.NewMenuItem("About pgTestBuilder", u.showAbout),
		),
	)
}

// showAbout: the icon, the name and version, the Nibbler eating a nibble (the
// 8-bit animation of QNibbler, internal/nibbler, running while the window is
// open), and where pgTestBuilder keeps its files.
func (u *appUI) showAbout() {
	icon := canvas.NewImageFromResource(appIcon)
	icon.FillMode = canvas.ImageFillContain
	icon.SetMinSize(fyne.NewSize(72, 72))
	title := widget.NewLabelWithStyle("pgTestBuilder "+version, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	sub := widget.NewLabel("Nibble-IT – small, safe test databases from production data")
	head := container.NewHBox(icon, container.NewVBox(layout.NewSpacer(), title, sub, layout.NewSpacer()))

	// the animation: scaled up with sharp pixels
	const scale = 4
	ink := theme.Color(theme.ColorNameForeground)
	scene := canvas.NewImageFromImage(nibbler.Frame(0, ink))
	scene.ScaleMode = canvas.ImageScalePixels
	scene.FillMode = canvas.ImageFillContain
	scene.SetMinSize(fyne.NewSize(nibbler.Width*scale, nibbler.Height*scale))
	anim := fyne.NewAnimation(time.Duration(nibbler.Loop*float64(time.Second)), func(f float32) {
		scene.Image = nibbler.Frame(float64(f)*nibbler.Loop, ink)
		scene.Refresh()
	})
	anim.Curve = fyne.AnimationLinear
	anim.RepeatCount = fyne.AnimationRepeatForever
	caption := widget.NewLabelWithStyle("8 bits = 1 byte  ·  4 bits = 1 nibble", fyne.TextAlignCenter, fyne.TextStyle{Italic: true})

	love := widget.NewLabelWithStyle("Coded with love by Robert de Laat – www.nibble-it.nl", fyne.TextAlignCenter, fyne.TextStyle{})

	// where the files are: readable, but smaller than the rest
	lines := []string{
		"Data folder: " + u.data.Dir,
		"(" + u.data.Why + ")",
	}
	if u.policy != nil {
		lines = append(lines, fmt.Sprintf("Masking policy: %s (fingerprint %s)", u.policy.Path, policyFingerprint(u.policy)),
			"Locales: "+localeDir(filepath.Dir(u.policy.Path)))
	}
	lines = append(lines, "Audit reports: "+u.auditDir(), "Detailed logs: "+u.logsDir())
	if u.dlogFile != nil {
		lines = append(lines, "Detailed log of this session: "+u.dlogFile.path)
	}
	if u.cat != nil {
		lines = append(lines, "Source: "+u.src.String()+", "+u.srcInfo.Product)
	}
	info := container.NewVBox()
	small := fyne.CurrentApp().Settings().Theme().Size(theme.SizeNameCaptionText)
	for _, line := range lines {
		t := canvas.NewText(line, theme.Color(theme.ColorNameForeground))
		t.TextSize = small
		info.Add(t)
	}

	var d dialog.Dialog
	closeBtn := widget.NewButton("Close", func() { d.Hide() })
	closeBtn.Importance = widget.HighImportance
	content := container.NewVBox(head, scene, caption, love, widget.NewSeparator(), container.NewPadded(info),
		container.NewHBox(layout.NewSpacer(), closeBtn))
	cd := dialog.NewCustomWithoutButtons("About pgTestBuilder", content, u.w)
	d = cd
	cd.SetOnClosed(anim.Stop)
	cd.Resize(fyne.NewSize(600, 0))
	cd.Show()
	anim.Start()
}
